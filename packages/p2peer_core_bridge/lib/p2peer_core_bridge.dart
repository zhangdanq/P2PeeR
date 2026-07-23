import 'dart:convert';

import 'package:flutter/services.dart';

class P2peerCoreConfig {
  const P2peerCoreConfig({
    required this.controlPlaneUrl,
    required this.peerId,
    required this.iceServers,
    this.turnUsername = '',
    this.turnCredential = '',
  });

  final String controlPlaneUrl;
  final String peerId;
  final List<String> iceServers;
  final String turnUsername;
  final String turnCredential;

  Map<String, Object> toJson() => {
    'control_plane_url': controlPlaneUrl,
    'peer_id': peerId,
    'ice_servers': iceServers,
    'turn_username': turnUsername,
    'turn_credential': turnCredential,
  };
}

class P2peerNode {
  const P2peerNode({
    required this.id,
    required this.name,
    required this.runtime,
    required this.status,
  });

  final String id;
  final String name;
  final String runtime;
  final String status;

  factory P2peerNode.fromJson(Map<String, dynamic> json) => P2peerNode(
    id: json['id'] as String? ?? '',
    name: json['name'] as String? ?? '',
    runtime: json['runtime'] as String? ?? '',
    status: json['status'] as String? ?? 'offline',
  );
}

class P2peerCatalogItem {
  const P2peerCatalogItem({
    required this.id,
    required this.name,
    required this.kind,
  });

  final String id;
  final String name;
  final String kind;

  factory P2peerCatalogItem.fromJson(Map<String, dynamic> json) =>
      P2peerCatalogItem(
        id: json['id'] as String? ?? '',
        name: json['name'] as String? ?? '',
        kind: json['kind'] as String? ?? 'file',
      );
}

class P2peerConnectResult {
  const P2peerConnectResult({
    required this.nodeId,
    required this.status,
    required this.message,
    required this.catalogItems,
  });

  final String nodeId;
  final String status;
  final String message;
  final List<P2peerCatalogItem> catalogItems;

  factory P2peerConnectResult.fromJson(Map<String, dynamic> json) =>
      P2peerConnectResult(
        nodeId: json['node_id'] as String? ?? '',
        status: json['status'] as String? ?? '',
        message: json['message'] as String? ?? '',
        catalogItems: (json['catalog_items'] as List<dynamic>? ?? const [])
            .map(
              (item) =>
                  P2peerCatalogItem.fromJson(item as Map<String, dynamic>),
            )
            .toList(growable: false),
      );
}

class P2peerCoreBridge {
  static const MethodChannel _channel = MethodChannel('p2peer_core_bridge');

  Future<int> create(P2peerCoreConfig config) async {
    return await _channel.invokeMethod<int>('create', {
          'config': jsonEncode(config.toJson()),
        }) ??
        0;
  }

  Future<void> login(String username, String password) async {
    await _channel.invokeMethod<String>('login', {
      'username': username,
      'password': password,
    });
  }

  Future<List<P2peerNode>> nodes() async {
    final raw = await _channel.invokeMethod<String>('nodes') ?? '[]';
    return (jsonDecode(raw) as List<dynamic>)
        .map((item) => P2peerNode.fromJson(item as Map<String, dynamic>))
        .toList(growable: false);
  }

  Future<P2peerConnectResult> connect(String nodeId) async {
    final raw =
        await _channel.invokeMethod<String>('connect', {'node_id': nodeId}) ??
        '{}';
    return P2peerConnectResult.fromJson(
      jsonDecode(raw) as Map<String, dynamic>,
    );
  }
}
