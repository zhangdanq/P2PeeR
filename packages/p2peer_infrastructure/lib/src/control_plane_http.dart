import 'dart:convert';

import 'package:http/http.dart' as http;
import 'package:p2peer_core/p2peer_core.dart';

final class ControlPlaneHttpException implements Exception {
  const ControlPlaneHttpException(this.message, {this.statusCode});

  final String message;
  final int? statusCode;

  @override
  String toString() => statusCode == null ? message : '$message ($statusCode)';
}

final class ControlPlaneHttpGateway implements ControlPlanePort {
  ControlPlaneHttpGateway({
    required Uri baseUri,
    http.Client? client,
    this.timeout = const Duration(seconds: 8),
  }) : _baseUri = baseUri,
       _client = client ?? http.Client();

  final Uri _baseUri;
  final http.Client _client;
  final Duration timeout;

  @override
  Future<String> authenticate(String username, String password) async {
    final response = await _client
        .post(
          _resolve('/v1/auth/login'),
          headers: const {'content-type': 'application/json'},
          body: jsonEncode({'username': username, 'password': password}),
        )
        .timeout(timeout);
    if (response.statusCode != 200) {
      throw ControlPlaneHttpException('登录失败', statusCode: response.statusCode);
    }
    final payload = _decodeObject(response.body);
    final token = payload['access_token'] as String? ?? '';
    if (token.isEmpty) {
      throw const ControlPlaneHttpException('控制面返回了空令牌');
    }
    return token;
  }

  @override
  Future<List<PeerNode>> listNodes(String token) async {
    final response = await _client
        .get(_resolve('/v1/nodes'), headers: {'authorization': 'Bearer $token'})
        .timeout(timeout);
    if (response.statusCode != 200) {
      throw ControlPlaneHttpException(
        '读取节点失败',
        statusCode: response.statusCode,
      );
    }
    final payload = jsonDecode(response.body);
    if (payload is! List) {
      throw const ControlPlaneHttpException('节点列表格式无效');
    }
    return payload
        .whereType<Map>()
        .map((item) => PeerNode.fromJson(item.cast<String, Object?>()))
        .toList(growable: false);
  }

  Uri _resolve(String path) =>
      _baseUri.replace(path: path, query: null, fragment: null);

  static Map<String, Object?> _decodeObject(String raw) {
    final value = jsonDecode(raw);
    if (value is! Map<String, Object?>) {
      throw const ControlPlaneHttpException('控制面响应格式无效');
    }
    return value;
  }
}
