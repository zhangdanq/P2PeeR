import 'package:flutter/material.dart';
import 'package:p2peer_core/p2peer_core.dart';
import 'package:p2peer_infrastructure/p2peer_infrastructure.dart';

import 'presentation/p2peer_app.dart';

void main() {
  const configuredUrl = String.fromEnvironment(
    'P2PEER_CONTROL_PLANE',
    defaultValue: 'http://49.232.132.184:18080',
  );
  final controlPlaneUri = Uri.parse(configuredUrl);
  final peerSession = WebRtcPeerSessionGateway(
    controlPlaneUri: controlPlaneUri,
  );
  final fileTransfer = P2PeerFileTransfer(peerSession: peerSession);
  final controller = P2PeerController(
    controlPlane: ControlPlaneHttpGateway(baseUri: controlPlaneUri),
    peerSession: peerSession,
  );

  runApp(
    P2PeerApp(
      controller: controller,
      fileTransfer: fileTransfer,
      terminalFactory: (verifier) =>
          P2PeerSshTerminal(peerSession: peerSession, verifyHostKey: verifier),
    ),
  );
}
