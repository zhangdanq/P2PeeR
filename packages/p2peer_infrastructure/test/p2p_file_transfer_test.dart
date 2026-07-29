import 'dart:async';
import 'dart:io';
import 'dart:typed_data';

import 'package:crypto/crypto.dart';
import 'package:flutter_webrtc/flutter_webrtc.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:p2peer_core/p2peer_core.dart';
import 'package:p2peer_infrastructure/p2peer_infrastructure.dart';
import 'package:p2peer_protocol/p2peer_protocol.dart';

const _transferId = '00112233445566778899aabbccddeeff';
const _otherTransferId = 'ffeeddccbbaa99887766554433221100';

void main() {
  test(
    'uploads Go-compatible chunks and completes after checksum echo',
    () async {
      final directory = await Directory.systemTemp.createTemp('p2peer-upload-');
      addTearDown(() => directory.delete(recursive: true));
      final bytes = Uint8List.fromList(
        List.generate(fileChunkSize + 3, (index) => index % 251),
      );
      final source = File('${directory.path}/source.bin');
      await source.writeAsBytes(bytes);

      final channel = _FakeDataChannel();
      final adapter = P2PeerFileTransfer.withChannel(
        channel,
        transferIdFactory: () => _transferId,
      );
      addTearDown(adapter.dispose);
      final updates = <TransferProgress>[];
      final subscription = adapter.progress.listen(updates.add);
      addTearDown(subscription.cancel);

      final chunks = <FileChunk>[];
      Envelope? finish;
      var received = 0;
      channel.onSend = (message) {
        if (message.isBinary) {
          final chunk = decodeFileChunk(message.binary);
          chunks.add(chunk);
          received += chunk.data.length;
          channel.receiveText(
            Envelope(
              type: fileAckType,
              requestId: _transferId,
              payload: {'received_bytes': received},
            ),
          );
          return;
        }

        final envelope = Envelope.decode(message.text);
        if (envelope.type == fileOpenRequestType) {
          expect(envelope.requestId, _transferId);
          expect(envelope.payloadAsMap(), {
            'operation': 'upload',
            'path': 'remote/source.bin',
            'size_bytes': bytes.length,
          });
          channel.receiveText(
            Envelope(
              type: fileOpenAcceptedType,
              requestId: _transferId,
              payload: {
                'path': 'remote/source.bin',
                'size_bytes': bytes.length,
                'chunk_size': fileChunkSize,
              },
            ),
          );
        } else if (envelope.type == fileFinishType) {
          finish = envelope;
          channel.receiveText(
            Envelope(
              type: fileCompleteType,
              requestId: _transferId,
              payload: {
                ...envelope.payloadAsMap(),
                'stored_path': '/srv/p2peer/share/remote/source.bin',
              },
            ),
          );
        }
      };

      await adapter.upload(
        localPath: source.path,
        remoteName: 'remote/source.bin',
      );

      expect(chunks, hasLength(2));
      expect(chunks[0].transferId, _transferId);
      expect(chunks[0].offset, 0);
      expect(chunks[0].data, bytes.sublist(0, fileChunkSize));
      expect(chunks[1].offset, fileChunkSize);
      expect(chunks[1].data, bytes.sublist(fileChunkSize));
      expect(finish!.payloadAsMap(), {
        'size_bytes': bytes.length,
        'sha256': sha256.convert(bytes).toString(),
      });
      expect(
        updates.map((update) => update.state),
        containsAllInOrder([
          'opening',
          'transferring',
          'verifying',
          'completed',
        ]),
      );
      expect(updates.last.bytesDone, bytes.length);
      expect(updates.last.bytesTotal, bytes.length);
      expect(updates.last.savedPath, '/srv/p2peer/share/remote/source.bin');
    },
  );

  test(
    'downloads chunks, acknowledges cumulatively, and commits the file',
    () async {
      final directory = await Directory.systemTemp.createTemp(
        'p2peer-download-',
      );
      addTearDown(() => directory.delete(recursive: true));
      final destination = File('${directory.path}/download.bin');
      final bytes = Uint8List.fromList(
        List.generate(fileChunkSize + 7, (index) => (index * 3) % 253),
      );
      final checksum = sha256.convert(bytes).toString();

      final channel = _FakeDataChannel();
      final adapter = P2PeerFileTransfer.withChannel(
        channel,
        transferIdFactory: () => _transferId,
      );
      addTearDown(adapter.dispose);
      final updates = <TransferProgress>[];
      final subscription = adapter.progress.listen(updates.add);
      addTearDown(subscription.cancel);

      final acknowledgements = <int>[];
      Envelope? complete;
      channel.onSend = (message) {
        if (message.isBinary) fail('download client must not send binary data');
        final envelope = Envelope.decode(message.text);
        switch (envelope.type) {
          case fileOpenRequestType:
            expect(envelope.payloadAsMap(), {
              'operation': 'download',
              'path': 'movies/download.bin',
              'size_bytes': 0,
            });
            channel
              ..receiveText(
                Envelope(
                  type: fileOpenAcceptedType,
                  requestId: _transferId,
                  payload: {
                    'path': 'movies/download.bin',
                    'size_bytes': bytes.length,
                    'chunk_size': fileChunkSize,
                  },
                ),
              )
              ..receiveBinary(
                encodeFileChunk(
                  _transferId,
                  0,
                  bytes.sublist(0, fileChunkSize),
                ),
              )
              ..receiveBinary(
                encodeFileChunk(
                  _transferId,
                  fileChunkSize,
                  bytes.sublist(fileChunkSize),
                ),
              )
              ..receiveText(
                Envelope(
                  type: fileFinishType,
                  requestId: _transferId,
                  payload: {'size_bytes': bytes.length, 'sha256': checksum},
                ),
              );
          case fileAckType:
            acknowledgements.add(
              envelope.payloadAsMap()['received_bytes']! as int,
            );
          case fileCompleteType:
            complete = envelope;
        }
      };

      await adapter.download(
        remotePath: 'movies/download.bin',
        localPath: destination.path,
      );

      expect(await destination.readAsBytes(), bytes);
      expect(acknowledgements, [fileChunkSize, bytes.length]);
      expect(complete!.payloadAsMap(), {
        'size_bytes': bytes.length,
        'sha256': checksum,
      });
      expect(
        updates.map((update) => update.state),
        containsAllInOrder([
          'opening',
          'transferring',
          'verifying',
          'committing',
          'completed',
        ]),
      );
      expect(
        directory.listSync().where((entry) => entry.path.endsWith('.part')),
        isEmpty,
      );
    },
  );

  test(
    'rejects an invalid download offset and removes the part file',
    () async {
      final directory = await Directory.systemTemp.createTemp(
        'p2peer-invalid-',
      );
      addTearDown(() => directory.delete(recursive: true));
      final destination = File('${directory.path}/download.bin');

      final channel = _FakeDataChannel();
      final adapter = P2PeerFileTransfer.withChannel(
        channel,
        transferIdFactory: () => _transferId,
      );
      addTearDown(adapter.dispose);
      Envelope? protocolError;
      channel.onSend = (message) {
        if (message.isBinary) return;
        final envelope = Envelope.decode(message.text);
        if (envelope.type == fileOpenRequestType) {
          channel
            ..receiveText(
              const Envelope(
                type: fileOpenAcceptedType,
                requestId: _transferId,
                payload: {
                  'path': 'bad.bin',
                  'size_bytes': 4,
                  'chunk_size': fileChunkSize,
                },
              ),
            )
            ..receiveBinary(encodeFileChunk(_transferId, 1, [1, 2, 3, 4]));
        } else if (envelope.type == fileErrorType) {
          protocolError = envelope;
        }
      };

      await expectLater(
        adapter.download(remotePath: 'bad.bin', localPath: destination.path),
        throwsA(isA<ProtocolException>()),
      );

      expect(await destination.exists(), isFalse);
      expect(protocolError?.error?.code, 'invalid_frame');
      expect(
        directory.listSync().where((entry) => entry.path.endsWith('.part')),
        isEmpty,
      );
    },
  );

  test('fails closed when the inbound transfer queue overflows', () async {
    final directory = await Directory.systemTemp.createTemp('p2peer-overflow-');
    addTearDown(() => directory.delete(recursive: true));
    final destination = File('${directory.path}/download.bin');

    final channel = _FakeDataChannel();
    final adapter = P2PeerFileTransfer.withChannel(
      channel,
      transferIdFactory: () => _transferId,
    );
    addTearDown(adapter.dispose);
    Envelope? protocolError;
    channel.onSend = (message) {
      if (message.isBinary) return;
      final envelope = Envelope.decode(message.text);
      if (envelope.type == fileOpenRequestType) {
        channel.receiveText(
          const Envelope(
            type: fileOpenAcceptedType,
            requestId: _transferId,
            payload: {
              'path': 'overflow.bin',
              'size_bytes': fileChunkSize * 65,
              'chunk_size': fileChunkSize,
            },
          ),
        );
        final chunk = encodeFileChunk(_transferId, 0, Uint8List(fileChunkSize));
        for (var index = 0; index < 65; index++) {
          channel.receiveBinary(chunk);
        }
      } else if (envelope.type == fileErrorType) {
        protocolError = envelope;
      }
    };

    await expectLater(
      adapter.download(remotePath: 'overflow.bin', localPath: destination.path),
      throwsA(
        isA<ProtocolException>().having(
          (error) => error.message,
          'message',
          'transfer inbound queue overflow',
        ),
      ),
    );

    expect(protocolError?.error?.code, 'invalid_frame');
    expect(await destination.exists(), isFalse);
    expect(
      directory.listSync().where((entry) => entry.path.endsWith('.part')),
      isEmpty,
    );
  });

  test('cancel sends file.cancel and terminates the active upload', () async {
    final directory = await Directory.systemTemp.createTemp('p2peer-cancel-');
    addTearDown(() => directory.delete(recursive: true));
    final source = File('${directory.path}/source.bin');
    await source.writeAsBytes([1, 2, 3, 4]);

    final channel = _FakeDataChannel();
    final adapter = P2PeerFileTransfer.withChannel(
      channel,
      transferIdFactory: () => _transferId,
    );
    addTearDown(adapter.dispose);
    final finishSent = Completer<void>();
    Envelope? cancel;
    channel.onSend = (message) {
      if (message.isBinary) return;
      final envelope = Envelope.decode(message.text);
      if (envelope.type == fileOpenRequestType) {
        channel.receiveText(
          const Envelope(
            type: fileOpenAcceptedType,
            requestId: _transferId,
            payload: {
              'path': 'source.bin',
              'size_bytes': 4,
              'chunk_size': fileChunkSize,
            },
          ),
        );
      } else if (envelope.type == fileFinishType) {
        finishSent.complete();
      } else if (envelope.type == fileCancelType) {
        cancel = envelope;
      }
    };

    final upload = adapter.upload(
      localPath: source.path,
      remoteName: 'source.bin',
    );
    await finishSent.future;
    await adapter.cancel(_transferId);

    await expectLater(
      upload,
      throwsA(
        isA<FileTransferException>().having(
          (error) => error.code,
          'code',
          'cancelled',
        ),
      ),
    );
    expect(cancel?.payloadAsMap(), {'reason': 'transfer cancelled'});
  });

  test('allows only one transfer to start concurrently', () async {
    final directory = await Directory.systemTemp.createTemp('p2peer-busy-');
    addTearDown(() => directory.delete(recursive: true));
    final firstSource = File('${directory.path}/first.bin');
    final secondSource = File('${directory.path}/second.bin');
    await firstSource.writeAsBytes([1]);
    await secondSource.writeAsBytes([2]);

    final channel = _FakeDataChannel();
    var idIndex = 0;
    final ids = [_transferId, _otherTransferId];
    final adapter = P2PeerFileTransfer.withChannel(
      channel,
      transferIdFactory: () => ids[idIndex++],
    );
    addTearDown(adapter.dispose);
    final openSent = Completer<String>();
    channel.onSend = (message) {
      if (message.isBinary) return;
      final envelope = Envelope.decode(message.text);
      if (envelope.type == fileOpenRequestType && !openSent.isCompleted) {
        openSent.complete(envelope.requestId);
      }
    };

    Future<Object?> resultOf(Future<void> future) => future.then<Object?>(
      (_) => null,
      onError: (Object error, StackTrace _) => error,
    );

    final results = [
      resultOf(
        adapter.upload(localPath: firstSource.path, remoteName: 'first.bin'),
      ),
      resultOf(
        adapter.upload(localPath: secondSource.path, remoteName: 'second.bin'),
      ),
    ];
    final activeId = await openSent.future;
    await adapter.cancel(activeId);
    final errors = await Future.wait(results);

    expect(
      errors.whereType<StateError>().single.message,
      'another file transfer is active',
    );
    expect(errors.whereType<FileTransferException>().single.code, 'cancelled');
    expect(
      channel.sent
          .where((message) => !message.isBinary)
          .map((message) => Envelope.decode(message.text))
          .where((envelope) => envelope.type == fileOpenRequestType),
      hasLength(1),
    );
  });
}

final class _FakeDataChannel extends RTCDataChannel {
  _FakeDataChannel() {
    messageStream = _messages.stream;
    stateChangeStream = _states.stream;
  }

  final StreamController<RTCDataChannelMessage> _messages =
      StreamController.broadcast(sync: true);
  final StreamController<RTCDataChannelState> _states =
      StreamController.broadcast(sync: true);
  final List<RTCDataChannelMessage> sent = [];
  FutureOr<void> Function(RTCDataChannelMessage message)? onSend;
  RTCDataChannelState _state = RTCDataChannelState.RTCDataChannelOpen;
  int amount = 0;

  @override
  RTCDataChannelState get state => _state;

  @override
  int get id => 1;

  @override
  String get label => 'transfer';

  @override
  int get bufferedAmount => amount;

  @override
  Future<int> getBufferedAmount() async => amount;

  @override
  Future<void> send(RTCDataChannelMessage message) async {
    sent.add(message);
    await onSend?.call(message);
  }

  void receiveText(Envelope envelope) {
    _messages.add(RTCDataChannelMessage(envelope.encode()));
  }

  void receiveBinary(Uint8List bytes) {
    _messages.add(RTCDataChannelMessage.fromBinary(bytes));
  }

  @override
  Future<void> close() async {
    if (_state == RTCDataChannelState.RTCDataChannelClosed) return;
    _state = RTCDataChannelState.RTCDataChannelClosed;
    onDataChannelState?.call(_state);
    _states.add(_state);
    await _messages.close();
    await _states.close();
  }
}
