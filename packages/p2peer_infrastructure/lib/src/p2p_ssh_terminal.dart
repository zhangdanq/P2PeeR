import 'dart:async';
import 'dart:math';
import 'dart:typed_data';

import 'package:dartssh2/dartssh2.dart';
import 'package:flutter_webrtc/flutter_webrtc.dart';
import 'package:p2peer_core/p2peer_core.dart';
import 'package:p2peer_protocol/p2peer_protocol.dart';

import 'webrtc_peer_session.dart';

final class P2PeerSshTerminal implements TerminalPort {
  P2PeerSshTerminal({
    required WebRtcPeerSessionGateway peerSession,
    required HostKeyVerifier verifyHostKey,
  }) : _peerSession = peerSession,
       _verifyHostKey = verifyHostKey;

  final WebRtcPeerSessionGateway _peerSession;
  final HostKeyVerifier _verifyHostKey;
  final StreamController<Uint8List> _output = StreamController.broadcast(
    sync: true,
  );

  DataChannelSshSocket? _socket;
  SSHClient? _client;
  SSHSession? _session;
  StreamSubscription<Uint8List>? _stdout;
  StreamSubscription<Uint8List>? _stderr;

  @override
  Stream<Uint8List> get output => _output.stream;

  @override
  Future<void> open({required String username, String? password}) async {
    await close();
    final channel = _peerSession.sshChannel;
    if (channel == null ||
        channel.state != RTCDataChannelState.RTCDataChannelOpen) {
      throw StateError('SSH data channel is not ready');
    }
    final socket = await DataChannelSshSocket.open(channel);
    final client = SSHClient(
      socket,
      username: username,
      onPasswordRequest: password == null ? null : () => password,
      onVerifyHostKey: _verifyHostKey,
      handshakeTimeout: const Duration(seconds: 15),
      authTimeout: const Duration(seconds: 20),
      ident: 'P2PeeR_0.1',
    );
    final session = await client.shell(
      pty: const SSHPtyConfig(width: 100, height: 30),
    );
    _socket = socket;
    _client = client;
    _session = session;
    _stdout = session.stdout.listen(_output.add, onError: _output.addError);
    _stderr = session.stderr.listen(_output.add, onError: _output.addError);
  }

  @override
  Future<void> write(Uint8List data) async {
    final session = _session;
    if (session == null) throw StateError('SSH terminal is not open');
    session.write(data);
  }

  @override
  Future<void> resize(int columns, int rows) async {
    if (columns < 20 || rows < 5) return;
    _session?.resizeTerminal(columns, rows);
  }

  @override
  Future<void> close() async {
    await _stdout?.cancel();
    await _stderr?.cancel();
    _session?.close();
    _client?.close();
    await _socket?.close();
    _stdout = null;
    _stderr = null;
    _session = null;
    _client = null;
    _socket = null;
  }
}

final class DataChannelSshSocket implements SSHSocket {
  DataChannelSshSocket._(this._channel, this._tunnelId) {
    _sinkController.stream.listen(
      _enqueueOutbound,
      onError: _fail,
      onDone: close,
    );
    _channel.onMessage = _handleMessage;
    _channel.onDataChannelState = (state) {
      if (state == RTCDataChannelState.RTCDataChannelClosed) {
        _fail(StateError('SSH data channel closed'));
      }
    };
  }

  static Future<DataChannelSshSocket> open(RTCDataChannel channel) async {
    final socket = DataChannelSshSocket._(channel, _newTunnelId());
    final request = const Envelope(
      type: sshOpenRequestType,
      payload: {'client_version': 'p2peer-flutter/0.1'},
    );
    await channel.send(
      RTCDataChannelMessage(
        Envelope(
          type: request.type,
          requestId: socket._tunnelId,
          payload: request.payload,
        ).encode(),
      ),
    );
    await socket._opened.future.timeout(const Duration(seconds: 15));
    return socket;
  }

  final RTCDataChannel _channel;
  final String _tunnelId;
  final StreamController<Uint8List> _inputController = StreamController(
    sync: true,
  );
  final StreamController<List<int>> _sinkController = StreamController(
    sync: true,
  );
  final Completer<void> _opened = Completer<void>();
  final Completer<void> _done = Completer<void>();
  Future<void> _sendChain = Future.value();
  bool _closed = false;

  @override
  Stream<Uint8List> get stream => _inputController.stream;

  @override
  StreamSink<List<int>> get sink => _sinkController.sink;

  @override
  Future<void> get done => _done.future;

  void _handleMessage(RTCDataChannelMessage message) {
    try {
      if (!message.isBinary) {
        final envelope = Envelope.decode(message.text);
        if (envelope.requestId != _tunnelId) return;
        if (envelope.type == sshOpenAcceptedType) {
          if (!_opened.isCompleted) _opened.complete();
        } else if (envelope.type == sshErrorType) {
          _fail(StateError(envelope.error?.message ?? 'remote SSH error'));
        } else if (envelope.type == sshCloseType) {
          close();
        }
        return;
      }
      final frame = decodeSshData(message.binary);
      if (frame.tunnelId == _tunnelId && !_inputController.isClosed) {
        _inputController.add(frame.data);
      }
    } catch (error, stack) {
      _fail(error, stack);
    }
  }

  void _enqueueOutbound(List<int> data) {
    if (_closed || data.isEmpty) return;
    final copy = Uint8List.fromList(data);
    _sendChain = _sendChain
        .then<void>((_) async {
          for (var offset = 0; offset < copy.length; offset += sshDataMaxSize) {
            final end = min(offset + sshDataMaxSize, copy.length);
            final frame = encodeSshData(
              _tunnelId,
              Uint8List.sublistView(copy, offset, end),
            );
            await _channel.send(RTCDataChannelMessage.fromBinary(frame));
          }
        })
        .catchError((Object error, StackTrace stack) {
          _fail(error, stack);
        });
  }

  @override
  Future<void> close() async {
    if (_closed) return done;
    _closed = true;
    if (_channel.state == RTCDataChannelState.RTCDataChannelOpen) {
      final envelope = Envelope(
        type: sshCloseType,
        requestId: _tunnelId,
        payload: const {'reason': 'client_close'},
      );
      await _channel.send(RTCDataChannelMessage(envelope.encode()));
    }
    await _inputController.close();
    if (!_sinkController.isClosed) await _sinkController.close();
    if (!_done.isCompleted) _done.complete();
    return done;
  }

  @override
  void destroy() {
    _fail(StateError('SSH socket destroyed'));
  }

  void _fail(Object error, [StackTrace? stack]) {
    if (!_opened.isCompleted) _opened.completeError(error, stack);
    if (!_inputController.isClosed) _inputController.addError(error, stack);
    if (!_done.isCompleted) _done.completeError(error, stack);
    _closed = true;
  }

  static String _newTunnelId() {
    final random = Random.secure();
    return List.generate(
      16,
      (_) => random.nextInt(256).toRadixString(16).padLeft(2, '0'),
    ).join();
  }
}
