import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:p2peer_core_bridge/p2peer_core_bridge.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  const channel = MethodChannel('p2peer_core_bridge');

  tearDown(() async {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(channel, null);
  });

  test('create sends versioned JSON config to native Core', () async {
    MethodCall? captured;
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(channel, (call) async {
          captured = call;
          return 1;
        });

    final version = await P2peerCoreBridge().create(
      const P2peerCoreConfig(
        controlPlaneUrl: 'http://127.0.0.1:18080',
        peerId: 'ios-test',
        iceServers: ['stun:127.0.0.1:3478'],
      ),
    );

    expect(version, 1);
    expect(captured?.method, 'create');
    expect(
      (captured?.arguments as Map)['config'],
      contains('control_plane_url'),
    );
  });
}
