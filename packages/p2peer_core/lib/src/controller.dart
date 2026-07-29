import 'dart:async';

import 'models.dart';
import 'ports.dart';

final class P2PeerController {
  P2PeerController({
    required ControlPlanePort controlPlane,
    required PeerSessionPort peerSession,
  }) : _controlPlane = controlPlane,
       _peerSession = peerSession;

  final ControlPlanePort _controlPlane;
  final PeerSessionPort _peerSession;
  final StreamController<ClientSnapshot> _changes = StreamController.broadcast(
    sync: true,
  );

  ClientSnapshot _snapshot = const ClientSnapshot.signedOut();
  String _token = '';

  ClientSnapshot get snapshot => _snapshot;
  Stream<ClientSnapshot> get changes => _changes.stream;

  Future<void> signIn(String username, String password) async {
    _emit(
      _snapshot.copyWith(
        phase: ClientPhase.authenticating,
        account: username,
        error: '',
      ),
    );
    try {
      _token = await _controlPlane.authenticate(username, password);
      final nodes = await _controlPlane.listNodes(_token);
      _emit(
        ClientSnapshot(
          phase: ClientPhase.ready,
          account: username,
          nodes: nodes,
        ),
      );
    } catch (error) {
      _token = '';
      _emit(
        _snapshot.copyWith(phase: ClientPhase.failed, error: error.toString()),
      );
      rethrow;
    }
  }

  Future<void> refreshNodes() async {
    _requireToken();
    final nodes = await _controlPlane.listNodes(_token);
    _emit(_snapshot.copyWith(nodes: nodes, error: ''));
  }

  Future<void> connect(String nodeId) async {
    _requireToken();
    final node = _snapshot.nodes
        .where((candidate) => candidate.id == nodeId)
        .firstOrNull;
    if (node == null) {
      throw StateError('node $nodeId is not available');
    }
    _emit(
      _snapshot.copyWith(
        phase: ClientPhase.connecting,
        clearConnection: true,
        error: '',
      ),
    );
    try {
      final connection = await _peerSession.connect(token: _token, node: node);
      _emit(
        _snapshot.copyWith(
          phase: ClientPhase.connected,
          connection: connection,
        ),
      );
    } catch (error) {
      _emit(
        _snapshot.copyWith(phase: ClientPhase.failed, error: error.toString()),
      );
      rethrow;
    }
  }

  Future<void> signOut() async {
    await _peerSession.disconnect();
    _token = '';
    _emit(const ClientSnapshot.signedOut());
  }

  Future<void> dispose() async {
    await _peerSession.disconnect();
    await _changes.close();
  }

  void _requireToken() {
    if (_token.isEmpty) {
      throw StateError('not authenticated');
    }
  }

  void _emit(ClientSnapshot value) {
    _snapshot = value;
    if (!_changes.isClosed) {
      _changes.add(value);
    }
  }
}
