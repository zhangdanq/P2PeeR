import 'dart:async';
import 'dart:collection';
import 'dart:convert';
import 'dart:io';
import 'dart:math';
import 'dart:typed_data';

import 'package:crypto/crypto.dart';
import 'package:flutter_webrtc/flutter_webrtc.dart';
import 'package:p2peer_core/p2peer_core.dart';
import 'package:p2peer_protocol/p2peer_protocol.dart';

import 'webrtc_peer_session.dart';

const _fileBufferHighWater = 1024 * 1024;
const _fileBufferLowWater = 256 * 1024;
const _inboundQueueSize = 64;

const _openingState = 'opening';
const _transferringState = 'transferring';
const _verifyingState = 'verifying';
const _committingState = 'committing';
const _completedState = 'completed';
const _failedState = 'failed';
const _cancelledState = 'cancelled';

const _uploadOperation = 'upload';
const _downloadOperation = 'download';

typedef TransferIdFactory = String Function();

final class FileTransferException implements Exception {
  const FileTransferException({
    required this.transferId,
    required this.code,
    required this.message,
  });

  final String transferId;
  final String code;
  final String message;

  @override
  String toString() => 'FileTransferException($code): $message';
}

final class P2PeerFileTransfer implements FileTransferPort {
  P2PeerFileTransfer({
    required WebRtcPeerSessionGateway peerSession,
    TransferIdFactory? transferIdFactory,
  }) : _channelProvider = (() => peerSession.transferChannel),
       _transferIdFactory = transferIdFactory ?? _newTransferId;

  P2PeerFileTransfer.withChannel(
    RTCDataChannel channel, {
    TransferIdFactory? transferIdFactory,
  }) : _channelProvider = (() => channel),
       _transferIdFactory = transferIdFactory ?? _newTransferId;

  final RTCDataChannel? Function() _channelProvider;
  final TransferIdFactory _transferIdFactory;
  final StreamController<TransferProgress> _progress =
      StreamController.broadcast(sync: true);

  RTCDataChannel? _channel;
  StreamSubscription<RTCDataChannelMessage>? _messageSubscription;
  StreamSubscription<RTCDataChannelState>? _stateSubscription;
  final Queue<RTCDataChannelMessage> _inboundQueue = Queue();
  Future<void> _sendTail = Future.value();
  Completer<void>? _bufferLow;
  _ActiveTransfer? _active;
  bool _drainingInbound = false;
  bool _inboundOverflow = false;
  bool _starting = false;
  bool _disposed = false;

  @override
  Stream<TransferProgress> get progress => _progress.stream;

  @override
  Future<void> upload({
    required String localPath,
    required String remoteName,
  }) async {
    final source = File(localPath);
    final stat = await source.stat();
    if (stat.type != FileSystemEntityType.file) {
      throw FileSystemException(
        'upload source must be a regular file',
        localPath,
      );
    }

    final openedSource = await source.open(mode: FileMode.read);
    late final _ActiveTransfer transfer;
    try {
      transfer = await _startTransfer(
        direction: TransferDirection.upload,
        name: remoteName.trim().isEmpty ? _basename(localPath) : remoteName,
        total: stat.size,
      );
    } catch (_) {
      await openedSource.close();
      rethrow;
    }
    transfer.source = openedSource;

    try {
      _emit(transfer, _openingState, 0);
      await _sendEnvelope(
        transfer,
        Envelope(
          type: fileOpenRequestType,
          requestId: transfer.id,
          payload: {
            'operation': _uploadOperation,
            'path': transfer.name,
            'size_bytes': stat.size,
          },
        ),
      );

      final accepted = await transfer.accepted.future;
      if (accepted == null) return _finishAwait(transfer);
      if (accepted.sizeBytes != stat.size) {
        throw ProtocolException(
          'accepted upload size ${accepted.sizeBytes} does not match ${stat.size}',
        );
      }

      await _sendUpload(transfer);
      await _finishAwait(transfer);
    } catch (error, stack) {
      if (!transfer.terminal) {
        await _fail(transfer, error, stack: stack, notifyRemote: false);
      }
      await _finishAwait(transfer);
    }
  }

  @override
  Future<void> download({
    required String remotePath,
    required String localPath,
  }) async {
    final destination = File(localPath);
    if (await _entityExists(destination.path)) {
      throw FileSystemException('destination already exists', localPath);
    }

    final transfer = await _startTransfer(
      direction: TransferDirection.download,
      name: _basename(localPath),
      total: 0,
    );
    transfer.destination = destination;

    try {
      _emit(transfer, _openingState, 0);
      await _sendEnvelope(
        transfer,
        Envelope(
          type: fileOpenRequestType,
          requestId: transfer.id,
          payload: {
            'operation': _downloadOperation,
            'path': remotePath,
            'size_bytes': 0,
          },
        ),
      );

      final accepted = await transfer.accepted.future;
      if (accepted == null) return _finishAwait(transfer);
      await _finishAwait(transfer);
    } catch (error, stack) {
      if (!transfer.terminal) {
        await _fail(transfer, error, stack: stack, notifyRemote: false);
      }
      await _finishAwait(transfer);
    }
  }

  @override
  Future<void> cancel(String transferId) async {
    final transfer = _active;
    if (transfer == null || transfer.id != transferId || transfer.terminal) {
      throw StateError('transfer $transferId is not active');
    }
    const reason = 'transfer cancelled';
    final error = FileTransferException(
      transferId: transfer.id,
      code: 'cancelled',
      message: reason,
    );
    await _finish(
      transfer,
      state: _cancelledState,
      error: error,
      beforeCleanup: () => _sendEnvelopeUnchecked(
        transfer,
        Envelope(
          type: fileCancelType,
          requestId: transfer.id,
          payload: const {'reason': reason},
        ),
      ),
    );
  }

  Future<void> dispose() async {
    if (_disposed) return;
    _disposed = true;
    final transfer = _active;
    if (transfer != null && !transfer.terminal) {
      await _fail(
        transfer,
        StateError('file transfer adapter disposed'),
        notifyRemote: false,
        cancelled: true,
      );
    }
    await _messageSubscription?.cancel();
    await _stateSubscription?.cancel();
    _messageSubscription = null;
    _stateSubscription = null;
    _channel = null;
    _inboundQueue.clear();
    await _progress.close();
  }

  Future<_ActiveTransfer> _startTransfer({
    required TransferDirection direction,
    required String name,
    required int total,
  }) async {
    if (_disposed) throw StateError('file transfer adapter is disposed');
    if (_active != null || _starting) {
      throw StateError('another file transfer is active');
    }
    _starting = true;
    try {
      final id = _transferIdFactory();
      _validateTransferId(id);
      final channel = _channelProvider();
      if (channel == null ||
          channel.state != RTCDataChannelState.RTCDataChannelOpen) {
        throw StateError('file transfer data channel is not ready');
      }
      await _bindChannel(channel);
      if (_disposed) throw StateError('file transfer adapter is disposed');

      final transfer = _ActiveTransfer(
        id: id,
        name: name,
        direction: direction,
        total: total,
      );
      _inboundOverflow = false;
      _active = transfer;
      return transfer;
    } finally {
      _starting = false;
    }
  }

  Future<void> _bindChannel(RTCDataChannel channel) async {
    if (identical(channel, _channel)) return;
    await _messageSubscription?.cancel();
    await _stateSubscription?.cancel();
    _channel = channel;
    channel.bufferedAmountLowThreshold = _fileBufferLowWater;
    channel.onBufferedAmountLow = (_) {
      final ready = _bufferLow;
      if (ready != null && !ready.isCompleted) ready.complete();
    };
    _messageSubscription = channel.messageStream.listen(
      _enqueueInbound,
      onError: (Object error, StackTrace stack) {
        _failActive(error, stack: stack, cancelled: true);
      },
      onDone: () {
        _failActive(
          StateError('file transfer data channel closed'),
          cancelled: true,
        );
      },
    );
    _stateSubscription = channel.stateChangeStream.listen((state) {
      if (state == RTCDataChannelState.RTCDataChannelClosed) {
        _failActive(
          StateError('file transfer data channel closed'),
          cancelled: true,
        );
      }
    });
  }

  void _enqueueInbound(RTCDataChannelMessage message) {
    if (_disposed || _inboundOverflow) return;
    if (_inboundQueue.length >= _inboundQueueSize) {
      _inboundOverflow = true;
      _inboundQueue.clear();
      if (!_drainingInbound) {
        _drainingInbound = true;
        unawaited(_drainInbound());
      }
      return;
    }
    _inboundQueue.add(
      message.isBinary
          ? RTCDataChannelMessage.fromBinary(Uint8List.fromList(message.binary))
          : RTCDataChannelMessage(message.text),
    );
    if (_drainingInbound) return;
    _drainingInbound = true;
    unawaited(_drainInbound());
  }

  Future<void> _drainInbound() async {
    try {
      while (true) {
        if (_inboundOverflow) {
          final transfer = _active;
          if (transfer != null && !transfer.terminal) {
            await _failProtocol(
              transfer,
              const ProtocolException('transfer inbound queue overflow'),
              StackTrace.current,
            );
          }
          _inboundQueue.clear();
          return;
        }
        if (_inboundQueue.isEmpty) return;
        final message = _inboundQueue.removeFirst();
        try {
          await _handleInbound(message);
        } catch (error, stack) {
          final transfer = _active;
          if (transfer != null && !transfer.terminal) {
            await _failProtocol(transfer, error, stack);
          }
          _inboundQueue.clear();
        }
      }
    } finally {
      _drainingInbound = false;
    }
  }

  Future<void> _handleInbound(RTCDataChannelMessage message) async {
    if (message.isBinary) {
      await _handleBinary(message.binary);
      return;
    }
    await _handleText(Envelope.decode(message.text));
  }

  Future<void> _handleText(Envelope envelope) async {
    const knownTypes = {
      fileOpenRequestType,
      fileOpenAcceptedType,
      fileAckType,
      fileFinishType,
      fileCompleteType,
      fileCancelType,
      fileErrorType,
    };
    if (!knownTypes.contains(envelope.type)) {
      throw ProtocolException('unknown file message type "${envelope.type}"');
    }
    _validateTransferId(envelope.requestId);

    final transfer = _requireActive(envelope.requestId);
    switch (envelope.type) {
      case fileOpenAcceptedType:
        return _handleAccepted(transfer, envelope.payloadAsMap());
      case fileAckType:
        _handleAck(transfer, envelope.payloadAsMap());
        return;
      case fileFinishType:
        return _handleDownloadFinish(transfer, envelope.payloadAsMap());
      case fileCompleteType:
        return _handleUploadComplete(transfer, envelope.payloadAsMap());
      case fileCancelType:
        final payload = envelope.payloadAsMap();
        final reason = (payload['reason'] as String? ?? '').trim();
        return _finish(
          transfer,
          state: _cancelledState,
          error: FileTransferException(
            transferId: transfer.id,
            code: 'cancelled',
            message: reason.isEmpty ? 'remote cancelled transfer' : reason,
          ),
        );
      case fileErrorType:
        return _finish(
          transfer,
          state: _failedState,
          error: FileTransferException(
            transferId: transfer.id,
            code: envelope.error?.code ?? 'remote_error',
            message: envelope.error?.message ?? 'remote file transfer error',
          ),
        );
      default:
        throw ProtocolException(
          'file message "${envelope.type}" is invalid for the client',
        );
    }
  }

  Future<void> _handleAccepted(
    _ActiveTransfer transfer,
    Map<String, Object?> payload,
  ) async {
    if (transfer.state != _openingState || transfer.accepted.isCompleted) {
      throw const ProtocolException('duplicate or unexpected open accepted');
    }
    final size = _requiredNonNegativeInt(payload, 'size_bytes');
    final chunkSize = _requiredNonNegativeInt(payload, 'chunk_size');
    if (chunkSize != fileChunkSize) {
      throw ProtocolException('unexpected chunk size $chunkSize');
    }

    transfer.total = size;
    transfer.tracker.total = size;
    if (transfer.direction == TransferDirection.download) {
      await _prepareDownload(transfer);
    }
    transfer.accepted.complete(
      _OpenAccepted(sizeBytes: size, chunkSize: chunkSize),
    );
    _emit(transfer, _transferringState, transfer.bytesDone);
  }

  void _handleAck(_ActiveTransfer transfer, Map<String, Object?> payload) {
    if (transfer.direction != TransferDirection.upload ||
        (transfer.state != _transferringState &&
            transfer.state != _verifyingState)) {
      throw const ProtocolException('ACK is only valid for an active upload');
    }
    final received = _requiredNonNegativeInt(payload, 'received_bytes');
    if (received < transfer.bytesDone) {
      throw const ProtocolException('ACK bytes regressed');
    }
    if (received > transfer.total) {
      throw const ProtocolException('ACK exceeds expected size');
    }
    _emit(transfer, transfer.state, received);
  }

  Future<void> _handleBinary(Uint8List raw) async {
    final frame = decodeFileChunk(raw);
    final transfer = _requireActive(frame.transferId);
    if (transfer.direction != TransferDirection.download ||
        transfer.state != _transferringState ||
        transfer.part == null) {
      throw const ProtocolException(
        'binary chunks are only valid for an active download',
      );
    }
    if (frame.offset != transfer.expectedOffset) {
      throw ProtocolException(
        'unexpected download offset ${frame.offset}, '
        'want ${transfer.expectedOffset}',
      );
    }
    final remaining = transfer.total - transfer.expectedOffset;
    if (remaining <= 0) {
      throw const ProtocolException('download has no remaining bytes');
    }
    final expectedSize = min(fileChunkSize, remaining);
    if (frame.data.length != expectedSize) {
      throw ProtocolException(
        'unexpected download chunk size ${frame.data.length}, '
        'want $expectedSize',
      );
    }

    await transfer.part!.writeFrom(frame.data);
    transfer.hasher.add(frame.data);
    transfer.expectedOffset += frame.data.length;
    await _sendEnvelope(
      transfer,
      Envelope(
        type: fileAckType,
        requestId: transfer.id,
        payload: {'received_bytes': transfer.expectedOffset},
      ),
    );
    _emit(transfer, _transferringState, transfer.expectedOffset);
  }

  Future<void> _handleDownloadFinish(
    _ActiveTransfer transfer,
    Map<String, Object?> payload,
  ) async {
    if (transfer.direction != TransferDirection.download ||
        transfer.state != _transferringState) {
      throw const ProtocolException(
        'finish is only valid for an active download',
      );
    }
    final size = _requiredNonNegativeInt(payload, 'size_bytes');
    final expectedHash = _requiredString(payload, 'sha256');
    _emit(transfer, _verifyingState, transfer.bytesDone);

    final actualHash = transfer.finishHash();
    if (transfer.expectedOffset != size || transfer.total != size) {
      throw const ProtocolException('download size mismatch');
    }
    if (actualHash != expectedHash) {
      throw const ProtocolException('download checksum mismatch');
    }

    _emit(transfer, _committingState, transfer.bytesDone);
    transfer.committing = true;
    try {
      await _commitDownload(transfer);
      try {
        await _sendEnvelope(
          transfer,
          Envelope(
            type: fileCompleteType,
            requestId: transfer.id,
            payload: {'size_bytes': size, 'sha256': expectedHash},
          ),
        );
      } catch (_) {
        // The verified file is already committed, matching the Go client's
        // completed-with-warning behavior when the final acknowledgement fails.
      }
      await _finish(transfer, state: _completedState, forceComplete: true);
    } catch (_) {
      transfer.committing = false;
      rethrow;
    }
  }

  Future<void> _handleUploadComplete(
    _ActiveTransfer transfer,
    Map<String, Object?> payload,
  ) async {
    if (transfer.direction != TransferDirection.upload ||
        transfer.state != _verifyingState) {
      throw const ProtocolException(
        'complete is only valid for a verifying upload',
      );
    }
    final size = _requiredNonNegativeInt(payload, 'size_bytes');
    final hash = _requiredString(payload, 'sha256');
    if (size != transfer.expectedSize) {
      throw const ProtocolException('upload completion size mismatch');
    }
    if (hash != transfer.expectedHash) {
      throw const ProtocolException('upload completion checksum mismatch');
    }
    final storedPath = payload['stored_path'];
    if (storedPath != null && storedPath is! String) {
      throw const ProtocolException('stored_path must be a string');
    }
    transfer.savedPath = storedPath as String?;
    await _finish(transfer, state: _completedState, forceComplete: true);
  }

  Future<void> _sendUpload(_ActiveTransfer transfer) async {
    final source = transfer.source!;
    var offset = 0;
    while (offset < transfer.total) {
      _requireRunning(transfer);
      await _waitForSendWindow(transfer);
      final chunk = await source.read(
        min(fileChunkSize, transfer.total - offset),
      );
      if (chunk.isEmpty) {
        throw FileSystemException('upload source ended unexpectedly');
      }
      transfer.hasher.add(chunk);
      await _sendBinary(transfer, encodeFileChunk(transfer.id, offset, chunk));
      offset += chunk.length;
    }

    transfer.expectedSize = offset;
    transfer.expectedHash = transfer.finishHash();
    _emit(transfer, _verifyingState, transfer.bytesDone);
    await _sendEnvelope(
      transfer,
      Envelope(
        type: fileFinishType,
        requestId: transfer.id,
        payload: {
          'size_bytes': transfer.expectedSize,
          'sha256': transfer.expectedHash,
        },
      ),
    );
  }

  Future<void> _prepareDownload(_ActiveTransfer transfer) async {
    final destination = transfer.destination!;
    if (await _entityExists(destination.path)) {
      throw FileSystemException('destination already exists', destination.path);
    }
    final separator = Platform.pathSeparator;
    final part = File(
      '${destination.parent.path}$separator.p2peer-${transfer.id}.part',
    );
    await part.create(exclusive: true);
    RandomAccessFile? openedPart;
    try {
      openedPart = await part.open(mode: FileMode.writeOnly);
      _requireRunning(transfer);
      transfer.partFile = part;
      transfer.part = openedPart;
    } catch (_) {
      await openedPart?.close();
      try {
        if (await part.exists()) await part.delete();
      } catch (_) {}
      rethrow;
    }
  }

  Future<void> _commitDownload(_ActiveTransfer transfer) async {
    final part = transfer.part!;
    await part.flush();
    await part.close();
    transfer.part = null;

    final destination = transfer.destination!;
    if (await _entityExists(destination.path)) {
      throw FileSystemException('destination already exists', destination.path);
    }
    await transfer.partFile!.rename(destination.path);
    transfer.partFile = null;
  }

  Future<void> _waitForSendWindow(_ActiveTransfer transfer) async {
    final channel = _requireChannel();
    var amount = await _bufferedAmount(channel);
    if (amount < _fileBufferHighWater) return;
    while (amount > _fileBufferLowWater) {
      _requireRunning(transfer);
      final ready = Completer<void>();
      _bufferLow = ready;
      await Future.any([
        ready.future,
        Future<void>.delayed(const Duration(milliseconds: 25)),
        transfer.done.future,
      ]);
      amount = await _bufferedAmount(channel);
    }
    _bufferLow = null;
  }

  Future<int> _bufferedAmount(RTCDataChannel channel) async {
    try {
      return await channel.getBufferedAmount();
    } catch (_) {
      return channel.bufferedAmount ?? 0;
    }
  }

  Future<void> _sendEnvelope(_ActiveTransfer transfer, Envelope envelope) =>
      _enqueueSend(() async {
        _requireRunning(transfer);
        _validateTransferId(envelope.requestId);
        await _requireChannel().send(RTCDataChannelMessage(envelope.encode()));
      });

  Future<void> _sendEnvelopeUnchecked(
    _ActiveTransfer transfer,
    Envelope envelope,
  ) => _enqueueSend(() async {
    if (!identical(_active, transfer)) return;
    await _requireChannel().send(RTCDataChannelMessage(envelope.encode()));
  });

  Future<void> _sendBinary(_ActiveTransfer transfer, Uint8List data) =>
      _enqueueSend(() async {
        _requireRunning(transfer);
        await _requireChannel().send(RTCDataChannelMessage.fromBinary(data));
      });

  Future<void> _enqueueSend(Future<void> Function() action) {
    final result = _sendTail.then((_) => action());
    _sendTail = result.then<void>((_) {}, onError: (_, _) {});
    return result;
  }

  Future<void> _failProtocol(
    _ActiveTransfer transfer,
    Object error,
    StackTrace stack,
  ) => _finish(
    transfer,
    state: _failedState,
    error: error,
    stack: stack,
    beforeCleanup: () => _sendEnvelopeUnchecked(
      transfer,
      Envelope(
        type: fileErrorType,
        requestId: transfer.id,
        error: ErrorBody(code: 'invalid_frame', message: _errorMessage(error)),
      ),
    ),
  );

  Future<void> _fail(
    _ActiveTransfer transfer,
    Object error, {
    StackTrace? stack,
    required bool notifyRemote,
    bool cancelled = false,
  }) => _finish(
    transfer,
    state: cancelled ? _cancelledState : _failedState,
    error: error,
    stack: stack,
    beforeCleanup: notifyRemote
        ? () => _sendEnvelopeUnchecked(
            transfer,
            Envelope(
              type: fileCancelType,
              requestId: transfer.id,
              payload: {'reason': error.toString()},
            ),
          )
        : null,
  );

  void _failActive(Object error, {StackTrace? stack, bool cancelled = false}) {
    final transfer = _active;
    if (transfer == null || transfer.terminal) return;
    unawaited(
      _fail(
        transfer,
        error,
        stack: stack,
        notifyRemote: false,
        cancelled: cancelled,
      ),
    );
  }

  Future<void> _finish(
    _ActiveTransfer transfer, {
    required String state,
    Object? error,
    StackTrace? stack,
    bool forceComplete = false,
    Future<void> Function()? beforeCleanup,
  }) async {
    if (transfer.terminal) return;
    if (transfer.committing && state != _completedState) {
      await transfer.done.future;
      return;
    }
    transfer.terminal = true;
    transfer.error = error;
    transfer.errorStack = stack;
    if (!transfer.accepted.isCompleted) transfer.accepted.complete(null);

    if (beforeCleanup != null) {
      try {
        await beforeCleanup();
      } catch (_) {
        // Preserve the original terminal result when notification fails.
      }
    }
    await _closeFiles(transfer, removePart: error != null);
    if (identical(_active, transfer)) _active = null;
    _emit(
      transfer,
      state,
      forceComplete ? transfer.total : transfer.bytesDone,
      forceComplete: forceComplete,
    );
    if (!transfer.done.isCompleted) transfer.done.complete();
  }

  Future<void> _closeFiles(
    _ActiveTransfer transfer, {
    required bool removePart,
  }) async {
    try {
      await transfer.source?.close();
    } catch (_) {}
    try {
      await transfer.part?.close();
    } catch (_) {}
    transfer.source = null;
    transfer.part = null;
    final partFile = transfer.partFile;
    if (removePart && partFile != null) {
      try {
        if (await partFile.exists()) await partFile.delete();
      } catch (_) {}
      transfer.partFile = null;
    }
  }

  Future<void> _finishAwait(_ActiveTransfer transfer) async {
    await transfer.done.future;
    final error = transfer.error;
    if (error != null) {
      Error.throwWithStackTrace(
        error,
        transfer.errorStack ?? StackTrace.current,
      );
    }
  }

  _ActiveTransfer _requireActive(String id) {
    final transfer = _active;
    if (transfer == null || transfer.id != id || transfer.terminal) {
      throw ProtocolException('transfer $id is not active');
    }
    return transfer;
  }

  void _requireRunning(_ActiveTransfer transfer) {
    if (!identical(_active, transfer) || transfer.terminal) {
      throw transfer.error ?? StateError('transfer ${transfer.id} stopped');
    }
  }

  RTCDataChannel _requireChannel() {
    final channel = _channel;
    if (channel == null ||
        channel.state != RTCDataChannelState.RTCDataChannelOpen) {
      throw StateError('file transfer data channel is not ready');
    }
    return channel;
  }

  void _emit(
    _ActiveTransfer transfer,
    String state,
    int bytesDone, {
    bool forceComplete = false,
  }) {
    if (bytesDone < transfer.bytesDone) bytesDone = transfer.bytesDone;
    if (transfer.total > 0 && bytesDone > transfer.total) {
      bytesDone = transfer.total;
    }
    transfer.state = state;
    transfer.bytesDone = forceComplete ? transfer.total : bytesDone;
    final speed = transfer.tracker.update(transfer.bytesDone);
    if (!_progress.isClosed) {
      _progress.add(
        TransferProgress(
          id: transfer.id,
          name: transfer.name,
          direction: transfer.direction,
          bytesDone: transfer.bytesDone,
          bytesTotal: transfer.total,
          bytesPerSecond: speed,
          state: state,
          savedPath: transfer.savedPath,
        ),
      );
    }
  }

  static String _newTransferId() {
    final random = Random.secure();
    return List.generate(
      16,
      (_) => random.nextInt(256).toRadixString(16).padLeft(2, '0'),
    ).join();
  }
}

final class _OpenAccepted {
  const _OpenAccepted({required this.sizeBytes, required this.chunkSize});

  final int sizeBytes;
  final int chunkSize;
}

final class _ActiveTransfer {
  _ActiveTransfer({
    required this.id,
    required this.name,
    required this.direction,
    required this.total,
  }) : tracker = _ProgressTracker(total),
       digestSink = _DigestSink() {
    hasher = sha256.startChunkedConversion(digestSink);
  }

  final String id;
  final String name;
  final TransferDirection direction;
  int total;
  final _ProgressTracker tracker;
  final Completer<_OpenAccepted?> accepted = Completer();
  final Completer<void> done = Completer();

  late final ByteConversionSink hasher;
  final _DigestSink digestSink;
  RandomAccessFile? source;
  File? destination;
  File? partFile;
  RandomAccessFile? part;
  String state = _openingState;
  int bytesDone = 0;
  int expectedOffset = 0;
  int expectedSize = 0;
  String expectedHash = '';
  String? savedPath;
  bool hashFinished = false;
  bool committing = false;
  bool terminal = false;
  Object? error;
  StackTrace? errorStack;

  String finishHash() {
    if (!hashFinished) {
      hasher.close();
      hashFinished = true;
    }
    return digestSink.value.toString();
  }
}

final class _DigestSink implements Sink<Digest> {
  Digest? _value;

  Digest get value {
    final result = _value;
    if (result == null) throw StateError('SHA-256 digest is not available');
    return result;
  }

  @override
  void add(Digest data) => _value = data;

  @override
  void close() {}
}

final class _ProgressTracker {
  _ProgressTracker(this.total);

  int total;
  final List<(DateTime, int)> _samples = [];

  int update(int bytes) {
    final now = DateTime.now();
    _samples.add((now, bytes));
    final cutoff = now.subtract(const Duration(seconds: 3));
    _samples.removeWhere((sample) => sample.$1.isBefore(cutoff));
    if (_samples.length < 2) return 0;
    final first = _samples.first;
    final elapsedMicros = now.difference(first.$1).inMicroseconds;
    if (elapsedMicros <= 0) return 0;
    return ((bytes - first.$2) * Duration.microsecondsPerSecond) ~/
        elapsedMicros;
  }
}

int _requiredNonNegativeInt(Map<String, Object?> payload, String key) {
  final value = payload[key];
  if (value is! int || value < 0) {
    throw ProtocolException('$key must be a non-negative integer');
  }
  return value;
}

String _requiredString(Map<String, Object?> payload, String key) {
  final value = payload[key];
  if (value is! String) throw ProtocolException('$key must be a string');
  return value;
}

String _errorMessage(Object error) =>
    error is ProtocolException ? error.message : error.toString();

Future<bool> _entityExists(String path) async =>
    await FileSystemEntity.type(path, followLinks: false) !=
    FileSystemEntityType.notFound;

void _validateTransferId(String value) {
  if (!RegExp(r'^[0-9a-f]{32}$').hasMatch(value)) {
    throw const ProtocolException(
      'transfer ID must be 32 lowercase hexadecimal characters',
    );
  }
}

String _basename(String path) {
  final normalized = path.replaceAll('\\', '/');
  final index = normalized.lastIndexOf('/');
  return index < 0 ? normalized : normalized.substring(index + 1);
}
