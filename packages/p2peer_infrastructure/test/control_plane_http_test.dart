import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:p2peer_infrastructure/p2peer_infrastructure.dart';

void main() {
  test('HTTP gateway maps auth and node responses into core models', () async {
    final gateway = ControlPlaneHttpGateway(
      baseUri: Uri.parse('http://control.test:18080'),
      client: MockClient((request) async {
        if (request.url.path == '/v1/auth/login') {
          return http.Response('{"access_token":"token-1"}', 200);
        }
        expect(request.headers['authorization'], 'Bearer token-1');
        return http.Response(
          '[{"id":"node-dev-001","name":"Home","runtime":"wsl","status":"online"}]',
          200,
        );
      }),
    );

    final token = await gateway.authenticate('alice', 'passw0rd');
    final nodes = await gateway.listNodes(token);
    expect(token, 'token-1');
    expect(nodes.single.isOnline, isTrue);
  });
}
