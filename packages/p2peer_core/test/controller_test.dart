import 'package:p2peer_core/p2peer_core.dart';
import 'package:test/test.dart';

void main() {
  test(
    'controller authenticates, lists nodes, and connects through ports',
    () async {
      final control = _FakeControlPlane();
      final peer = _FakePeerSession();
      final controller = P2PeerController(
        controlPlane: control,
        peerSession: peer,
      );

      await controller.signIn('alice', 'passw0rd');
      expect(controller.snapshot.phase, ClientPhase.ready);
      expect(controller.snapshot.nodes.single.id, 'node-dev-001');

      await controller.connect('node-dev-001');
      expect(controller.snapshot.phase, ClientPhase.connected);
      expect(controller.snapshot.connection?.catalog.single.name, 'sample.mp4');
      expect(peer.receivedToken, 'token-1');
    },
  );
}

final class _FakeControlPlane implements ControlPlanePort {
  @override
  Future<String> authenticate(String username, String password) async =>
      'token-1';

  @override
  Future<List<PeerNode>> listNodes(String token) async => const [
    PeerNode(
      id: 'node-dev-001',
      name: 'Home',
      runtime: 'wsl',
      status: 'online',
    ),
  ];
}

final class _FakePeerSession implements PeerSessionPort {
  String receivedToken = '';

  @override
  Future<PeerConnection> connect({
    required String token,
    required PeerNode node,
  }) async {
    receivedToken = token;
    return PeerConnection(
      node: node,
      catalog: const [
        CatalogEntry(
          id: 'media-1',
          name: 'sample.mp4',
          path: '/sample.mp4',
          kind: 'video',
          sizeBytes: 10,
          container: 'mp4',
          durationSeconds: 0,
          playable: true,
          playback: PlaybackProfile(
            requiresTranscode: false,
            preferredDelivery: 'direct',
            estimatedBitrateKbps: 768,
          ),
        ),
      ],
    );
  }

  @override
  Future<void> disconnect() async {}
}
