import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:flutter_webrtc/flutter_webrtc.dart';
import 'package:p2peer_core/p2peer_core.dart';
import 'package:p2peer_protocol/p2peer_protocol.dart';

final class WebRtcPeerSessionGateway implements PeerSessionPort {
  WebRtcPeerSessionGateway({
    required Uri controlPlaneUri,
    this.peerId = 'desktop-app',
    this.timeout = const Duration(seconds: 20),
  }) : _controlPlaneUri = controlPlaneUri;

  final Uri _controlPlaneUri;
  final String peerId;
  final Duration timeout;

  WebSocket? _signal;
  StreamSubscription<Object?>? _signalSubscription;
  RTCPeerConnection? _peerConnection;
  RTCDataChannel? _controlChannel;
  RTCDataChannel? _catalogChannel;
  RTCDataChannel? _transferChannel;
  RTCDataChannel? _sshChannel;
  String _nodeId = '';
  String _sessionId = '';
  int _catalogSequence = 0;
  bool _remoteDescriptionReady = false;
  final List<RTCIceCandidate> _pendingCandidates = [];
  Completer<void>? _controlReady;
  Completer<void>? _catalogReady;
  final Map<String, Completer<List<CatalogEntry>>> _catalogRequests = {};

  RTCDataChannel? get transferChannel => _transferChannel;
  RTCDataChannel? get sshChannel => _sshChannel;

  @override
  Future<PeerConnection> connect({
    required String token,
    required PeerNode node,
  }) async {
    await disconnect();
    _nodeId = node.id;
    _sessionId = '${node.id}-${DateTime.now().microsecondsSinceEpoch}';
    _controlReady = Completer<void>();
    _catalogReady = Completer<void>();

    final signal = await WebSocket.connect(
      _signalUri().toString(),
      headers: {'authorization': 'Bearer $token'},
    ).timeout(timeout);
    _signal = signal;
    _signalSubscription = signal.listen(
      _handleSignal,
      onError: (Object error, StackTrace stack) => _failPending(error),
      onDone: () => _failPending(StateError('signaling channel closed')),
    );

    final peerConnection = await createPeerConnection(const {
      'iceServers': <Object>[],
    });
    _peerConnection = peerConnection;
    peerConnection.onIceCandidate = (candidate) {
      if ((candidate.candidate ?? '').isEmpty) return;
      _sendSignal('webrtc.ice_candidate', jsonEncode(candidate.toMap()));
    };
    peerConnection.onConnectionState = (state) {
      if (state == RTCPeerConnectionState.RTCPeerConnectionStateFailed ||
          state == RTCPeerConnectionState.RTCPeerConnectionStateDisconnected) {
        _failPending(StateError('P2P connection failed'));
      }
    };

    _controlChannel = await peerConnection.createDataChannel(
      'control',
      RTCDataChannelInit(),
    );
    _catalogChannel = await peerConnection.createDataChannel(
      'catalog',
      RTCDataChannelInit(),
    );
    _transferChannel = await peerConnection.createDataChannel(
      'transfer',
      RTCDataChannelInit(),
    );
    _sshChannel = await peerConnection.createDataChannel(
      'ssh',
      RTCDataChannelInit(),
    );
    _bindControl(_controlChannel!);
    _bindCatalog(_catalogChannel!);

    final offer = await peerConnection.createOffer();
    await peerConnection.setLocalDescription(offer);
    await _sendSignal(
      'webrtc.offer',
      jsonEncode({'type': 'offer', 'sdp': offer.sdp ?? ''}),
    );

    await _controlReady!.future.timeout(timeout);
    await _catalogReady!.future.timeout(timeout);
    final catalog = await _requestCatalog('/');
    return PeerConnection(node: node, catalog: catalog);
  }

  @override
  Future<void> disconnect() async {
    for (final request in _catalogRequests.values) {
      if (!request.isCompleted) {
        request.completeError(StateError('session closed'));
      }
    }
    _catalogRequests.clear();
    await _controlChannel?.close();
    await _catalogChannel?.close();
    await _transferChannel?.close();
    await _sshChannel?.close();
    await _peerConnection?.close();
    await _peerConnection?.dispose();
    await _signalSubscription?.cancel();
    await _signal?.close();
    _controlChannel = null;
    _catalogChannel = null;
    _transferChannel = null;
    _sshChannel = null;
    _peerConnection = null;
    _signal = null;
    _signalSubscription = null;
    _remoteDescriptionReady = false;
    _pendingCandidates.clear();
  }

  void _bindControl(RTCDataChannel channel) {
    channel.onDataChannelState = (state) {
      if (state != RTCDataChannelState.RTCDataChannelOpen) return;
      final hello = Envelope(
        type: controlHelloType,
        payload: controlHelloPayload(peerId: peerId),
      ).encode();
      channel.send(
        RTCDataChannelMessage.fromBinary(
          Uint8List.fromList(utf8.encode(hello)),
        ),
      );
    };
    channel.onMessage = (message) {
      final envelope = _decodeEnvelope(message);
      if (envelope.type != controlHelloType) return;
      final payload = envelope.payloadAsMap();
      if (payload['protocol_version'] != protocolVersion) {
        _failPending(StateError('control protocol version mismatch'));
        return;
      }
      final ready = _controlReady;
      if (ready != null && !ready.isCompleted) ready.complete();
    };
  }

  void _bindCatalog(RTCDataChannel channel) {
    channel.onDataChannelState = (state) {
      if (state != RTCDataChannelState.RTCDataChannelOpen) return;
      final ready = _catalogReady;
      if (ready != null && !ready.isCompleted) ready.complete();
    };
    channel.onMessage = (message) {
      final envelope = _decodeEnvelope(message);
      final request = _catalogRequests.remove(envelope.requestId);
      if (request == null || request.isCompleted) return;
      if (envelope.type == catalogErrorType) {
        request.completeError(
          StateError(envelope.error?.message ?? 'remote catalog error'),
        );
        return;
      }
      if (envelope.type != catalogListResponseType) return;
      final rawItems = envelope.payloadAsMap()['items'];
      final items = rawItems is List
          ? rawItems
                .whereType<Map>()
                .map(
                  (value) =>
                      CatalogEntry.fromJson(value.cast<String, Object?>()),
                )
                .toList(growable: false)
          : const <CatalogEntry>[];
      request.complete(items);
    };
  }

  Future<List<CatalogEntry>> _requestCatalog(String path) async {
    final channel = _catalogChannel;
    if (channel == null) throw StateError('catalog channel is not ready');
    final requestId = 'catalog-${++_catalogSequence}';
    final result = Completer<List<CatalogEntry>>();
    _catalogRequests[requestId] = result;
    final envelope = Envelope(
      type: catalogListRequestType,
      requestId: requestId,
      payload: catalogListPayload(path: path),
    ).encode();
    await channel.send(
      RTCDataChannelMessage.fromBinary(
        Uint8List.fromList(utf8.encode(envelope)),
      ),
    );
    try {
      return await result.future.timeout(timeout);
    } finally {
      _catalogRequests.remove(requestId);
    }
  }

  void _handleSignal(Object? raw) {
    if (raw is! String) return;
    final message = jsonDecode(raw);
    if (message is! Map<String, Object?>) return;
    final type = message['type'] as String? ?? '';
    final bodyRaw = message['body'] as String? ?? '';
    if (type == 'webrtc.error') {
      _failPending(
        StateError(bodyRaw.isEmpty ? 'remote WebRTC error' : bodyRaw),
      );
      return;
    }
    final body = jsonDecode(bodyRaw);
    if (body is! Map<String, Object?>) return;
    if (type == 'webrtc.answer') {
      _applyAnswer(body);
    } else if (type == 'webrtc.ice_candidate') {
      _applyCandidate(body);
    }
  }

  Future<void> _applyAnswer(Map<String, Object?> body) async {
    final peerConnection = _peerConnection;
    if (peerConnection == null) return;
    await peerConnection.setRemoteDescription(
      RTCSessionDescription(
        body['sdp'] as String? ?? '',
        body['type'] as String? ?? 'answer',
      ),
    );
    _remoteDescriptionReady = true;
    for (final candidate in _pendingCandidates) {
      await peerConnection.addCandidate(candidate);
    }
    _pendingCandidates.clear();
  }

  Future<void> _applyCandidate(Map<String, Object?> body) async {
    final candidate = RTCIceCandidate(
      body['candidate'] as String?,
      body['sdpMid'] as String?,
      body['sdpMLineIndex'] as int?,
    );
    final peerConnection = _peerConnection;
    if (peerConnection == null) return;
    if (!_remoteDescriptionReady) {
      _pendingCandidates.add(candidate);
      return;
    }
    await peerConnection.addCandidate(candidate);
  }

  Future<void> _sendSignal(String type, String body) async {
    final signal = _signal;
    if (signal == null) throw StateError('signaling channel is not ready');
    signal.add(
      jsonEncode({
        'type': type,
        'session_id': _sessionId,
        'node_id': _nodeId,
        'peer_id': peerId,
        'body': body,
      }),
    );
  }

  Envelope _decodeEnvelope(RTCDataChannelMessage message) {
    final raw = message.isBinary ? utf8.decode(message.binary) : message.text;
    return Envelope.decode(raw);
  }

  Uri _signalUri() {
    final scheme = switch (_controlPlaneUri.scheme) {
      'http' => 'ws',
      'https' => 'wss',
      _ => throw ArgumentError.value(
        _controlPlaneUri,
        'controlPlaneUri',
        'unsupported scheme',
      ),
    };
    return _controlPlaneUri.replace(
      scheme: scheme,
      path: '/v1/signal',
      queryParameters: {'peer_id': peerId},
    );
  }

  void _failPending(Object error) {
    final control = _controlReady;
    if (control != null && !control.isCompleted) control.completeError(error);
    final catalog = _catalogReady;
    if (catalog != null && !catalog.isCompleted) catalog.completeError(error);
    for (final request in _catalogRequests.values) {
      if (!request.isCompleted) request.completeError(error);
    }
  }
}
