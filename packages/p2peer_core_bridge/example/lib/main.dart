import 'package:flutter/material.dart';
import 'package:p2peer_core_bridge/p2peer_core_bridge.dart';

void main() => runApp(const MaterialApp(home: CoreExample()));

class CoreExample extends StatefulWidget {
  const CoreExample({super.key});

  @override
  State<CoreExample> createState() => _CoreExampleState();
}

class _CoreExampleState extends State<CoreExample> {
  String _status = 'Core not created';

  Future<void> _create() async {
    final version = await P2peerCoreBridge().create(
      const P2peerCoreConfig(
        controlPlaneUrl: 'http://49.232.132.184:18080',
        peerId: 'p2peer-example',
        iceServers: ['stun:49.232.132.184:3478'],
      ),
    );
    setState(() => _status = 'Core API v$version');
  }

  @override
  Widget build(BuildContext context) => Scaffold(
    appBar: AppBar(title: const Text('P2PeeR Core Bridge')),
    body: Center(child: Text(_status)),
    floatingActionButton: FloatingActionButton(
      onPressed: _create,
      child: const Icon(Icons.play_arrow),
    ),
  );
}
