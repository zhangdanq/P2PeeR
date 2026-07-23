import 'dart:io';

import 'package:flutter/cupertino.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:p2peer_core_bridge/p2peer_core_bridge.dart';

void main() => runApp(const P2peerMobileApp());

class P2peerMobileApp extends StatelessWidget {
  const P2peerMobileApp({super.key});

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'P2PeeR',
      debugShowCheckedModeBanner: false,
      theme: ThemeData(
        colorScheme: ColorScheme.fromSeed(seedColor: const Color(0xFF3658D4)),
        useMaterial3: true,
        inputDecorationTheme: const InputDecorationTheme(
          border: OutlineInputBorder(),
        ),
      ),
      home: const LoginPage(),
    );
  }
}

class LoginPage extends StatefulWidget {
  const LoginPage({super.key});

  @override
  State<LoginPage> createState() => _LoginPageState();
}

class _LoginPageState extends State<LoginPage> {
  static const _defaultControlPlane = String.fromEnvironment(
    'P2PEER_CONTROL_PLANE',
    defaultValue: 'http://49.232.132.184:18080',
  );
  static const _defaultTurnUsername = String.fromEnvironment(
    'P2PEER_TURN_USERNAME',
  );
  static const _defaultTurnCredential = String.fromEnvironment(
    'P2PEER_TURN_CREDENTIAL',
  );

  final _bridge = P2peerCoreBridge();
  final _server = TextEditingController(text: _defaultControlPlane);
  final _username = TextEditingController();
  final _password = TextEditingController();
  final _turnUsername = TextEditingController(text: _defaultTurnUsername);
  final _turnCredential = TextEditingController(text: _defaultTurnCredential);
  bool _busy = false;
  bool _advanced = false;
  String? _error;

  Future<void> _login() async {
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final peerID =
          'p2peer-${Platform.operatingSystem}-${DateTime.now().millisecondsSinceEpoch}';
      await _bridge.create(
        P2peerCoreConfig(
          controlPlaneUrl: _server.text.trim(),
          peerId: peerID,
          iceServers: const [
            'stun:49.232.132.184:3478',
            'turn:49.232.132.184:3479?transport=udp',
            'turn:49.232.132.184:3479?transport=tcp',
          ],
          turnUsername: _turnUsername.text.trim(),
          turnCredential: _turnCredential.text,
        ),
      );
      await _bridge.login(_username.text.trim(), _password.text);
      final nodes = await _bridge.nodes();
      if (!mounted) return;
      await Navigator.of(context).pushReplacement(
        MaterialPageRoute(
          builder: (_) => NodesPage(bridge: _bridge, initialNodes: nodes),
        ),
      );
    } on PlatformException catch (error) {
      setState(() => _error = error.message ?? error.code);
    } catch (error) {
      setState(() => _error = error.toString());
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(title: const Text('P2PeeR')),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.all(20),
          children: [
            Text('连接你的私有网络', style: Theme.of(context).textTheme.headlineMedium),
            const SizedBox(height: 8),
            const Text('控制面只负责认证与信令，设备数据通过 P2P Core 传输。'),
            const SizedBox(height: 24),
            TextField(
              controller: _username,
              textInputAction: TextInputAction.next,
              decoration: const InputDecoration(labelText: '账号'),
            ),
            const SizedBox(height: 12),
            TextField(
              controller: _password,
              obscureText: true,
              onSubmitted: (_) => _login(),
              decoration: const InputDecoration(labelText: '密码'),
            ),
            const SizedBox(height: 12),
            ExpansionTile(
              tilePadding: EdgeInsets.zero,
              title: const Text('高级连接设置'),
              onExpansionChanged: (value) => setState(() => _advanced = value),
              initiallyExpanded: _advanced,
              children: [
                TextField(
                  controller: _server,
                  decoration: const InputDecoration(labelText: '控制面地址'),
                ),
                const SizedBox(height: 12),
                TextField(
                  controller: _turnUsername,
                  decoration: const InputDecoration(labelText: 'TURN 用户名'),
                ),
                const SizedBox(height: 12),
                TextField(
                  controller: _turnCredential,
                  obscureText: true,
                  decoration: const InputDecoration(labelText: 'TURN 密码'),
                ),
              ],
            ),
            if (_error != null) ...[
              const SizedBox(height: 12),
              Text(
                _error!,
                style: TextStyle(color: Theme.of(context).colorScheme.error),
              ),
            ],
            const SizedBox(height: 20),
            FilledButton.icon(
              onPressed: _busy ? null : _login,
              icon: _busy
                  ? const SizedBox.square(
                      dimension: 18,
                      child: CircularProgressIndicator(strokeWidth: 2),
                    )
                  : const Icon(Icons.lock_open),
              label: Text(_busy ? '正在连接…' : '进入 P2PeeR'),
            ),
          ],
        ),
      ),
    );
  }
}

class NodesPage extends StatefulWidget {
  const NodesPage({
    super.key,
    required this.bridge,
    required this.initialNodes,
  });
  final P2peerCoreBridge bridge;
  final List<P2peerNode> initialNodes;

  @override
  State<NodesPage> createState() => _NodesPageState();
}

class _NodesPageState extends State<NodesPage> {
  late List<P2peerNode> _nodes = widget.initialNodes;
  String? _connectingNode;
  P2peerConnectResult? _connection;
  String? _error;

  Future<void> _refresh() async {
    try {
      final nodes = await widget.bridge.nodes();
      if (mounted) setState(() => _nodes = nodes);
    } catch (error) {
      if (mounted) setState(() => _error = error.toString());
    }
  }

  Future<void> _connect(P2peerNode node) async {
    setState(() {
      _connectingNode = node.id;
      _error = null;
    });
    try {
      final connection = await widget.bridge.connect(node.id);
      if (mounted) setState(() => _connection = connection);
    } on PlatformException catch (error) {
      if (mounted) setState(() => _error = error.message ?? error.code);
    } finally {
      if (mounted) setState(() => _connectingNode = null);
    }
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(
        title: const Text('我的设备'),
        actions: [
          IconButton(onPressed: _refresh, icon: const Icon(Icons.refresh)),
        ],
      ),
      body: RefreshIndicator(
        onRefresh: _refresh,
        child: ListView(
          padding: const EdgeInsets.all(16),
          children: [
            if (_connection != null)
              Card(
                color: Theme.of(context).colorScheme.primaryContainer,
                child: ListTile(
                  leading: const Icon(Icons.security),
                  title: Text('P2P 已连接 · ${_connection!.status}'),
                  subtitle: Text(
                    '${_connection!.message}\n共享项目 ${_connection!.catalogItems.length} 个',
                  ),
                ),
              ),
            if (_error != null)
              Padding(
                padding: const EdgeInsets.only(bottom: 12),
                child: Text(
                  _error!,
                  style: TextStyle(color: Theme.of(context).colorScheme.error),
                ),
              ),
            for (final node in _nodes)
              Card(
                child: ListTile(
                  leading: Icon(
                    node.status == 'online'
                        ? CupertinoIcons.dot_radiowaves_left_right
                        : CupertinoIcons.circle,
                  ),
                  title: Text(node.name.isEmpty ? node.id : node.name),
                  subtitle: Text(
                    '${node.runtime} · ${node.status}\n${node.id}',
                  ),
                  isThreeLine: true,
                  trailing: _connectingNode == node.id
                      ? const SizedBox.square(
                          dimension: 22,
                          child: CircularProgressIndicator(strokeWidth: 2),
                        )
                      : FilledButton.tonal(
                          onPressed: node.status == 'online'
                              ? () => _connect(node)
                              : null,
                          child: const Text('连接'),
                        ),
                ),
              ),
          ],
        ),
      ),
    );
  }
}
