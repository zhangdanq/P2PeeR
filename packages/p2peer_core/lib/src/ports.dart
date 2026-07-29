import 'dart:async';
import 'dart:typed_data';

import 'models.dart';

abstract interface class ControlPlanePort {
  Future<String> authenticate(String username, String password);
  Future<List<PeerNode>> listNodes(String token);
}

abstract interface class PeerSessionPort {
  Future<PeerConnection> connect({
    required String token,
    required PeerNode node,
  });
  Future<void> disconnect();
}

abstract interface class FileTransferPort {
  Stream<TransferProgress> get progress;
  Future<void> upload({required String localPath, required String remoteName});
  Future<void> download({
    required String remotePath,
    required String localPath,
  });
  Future<void> cancel(String transferId);
}

abstract interface class TerminalPort {
  Stream<Uint8List> get output;
  Future<void> open({required String username, String? password});
  Future<void> write(Uint8List data);
  Future<void> resize(int columns, int rows);
  Future<void> close();
}

typedef HostKeyVerifier =
    FutureOr<bool> Function(String type, Uint8List fingerprint);
typedef TerminalPortFactory = TerminalPort Function(HostKeyVerifier verifier);
