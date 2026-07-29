import 'dart:typed_data';

import 'envelope.dart';

const fileChunkSize = 32 * 1024;
const fileChunkHeaderSize = 29;
const sshDataMaxSize = 16 * 1024;
const sshDataHeaderSize = 21;

const _fileMagic = 0x50325046;
const _sshMagic = 0x50325053;
const _frameVersion = 1;
const _idBytes = 16;

final class FileChunk {
  const FileChunk({
    required this.transferId,
    required this.offset,
    required this.data,
  });

  final String transferId;
  final int offset;
  final Uint8List data;
}

final class SshDataFrame {
  const SshDataFrame({required this.tunnelId, required this.data});

  final String tunnelId;
  final Uint8List data;
}

Uint8List encodeFileChunk(String transferId, int offset, List<int> data) {
  if (offset < 0) {
    throw const ProtocolException('file chunk offset must not be negative');
  }
  _validatePayload(data, fileChunkSize, 'file chunk');
  final frame = Uint8List(fileChunkHeaderSize + data.length);
  final view = ByteData.sublistView(frame);
  view.setUint32(0, _fileMagic);
  frame[4] = _frameVersion;
  frame.setRange(5, 21, _decodeId(transferId));
  view.setUint64(21, offset);
  frame.setRange(fileChunkHeaderSize, frame.length, data);
  return frame;
}

FileChunk decodeFileChunk(List<int> raw) {
  if (raw.length < fileChunkHeaderSize) {
    throw const ProtocolException(
      'file chunk frame is shorter than its header',
    );
  }
  final bytes = Uint8List.fromList(raw);
  final view = ByteData.sublistView(bytes);
  if (view.getUint32(0) != _fileMagic || bytes[4] != _frameVersion) {
    throw const ProtocolException('invalid file chunk frame');
  }
  final data = Uint8List.sublistView(bytes, fileChunkHeaderSize);
  _validatePayload(data, fileChunkSize, 'file chunk');
  return FileChunk(
    transferId: _encodeHex(Uint8List.sublistView(bytes, 5, 21)),
    offset: view.getUint64(21),
    data: Uint8List.fromList(data),
  );
}

Uint8List encodeSshData(String tunnelId, List<int> data) {
  _validatePayload(data, sshDataMaxSize, 'SSH data');
  final frame = Uint8List(sshDataHeaderSize + data.length);
  final view = ByteData.sublistView(frame);
  view.setUint32(0, _sshMagic);
  frame[4] = _frameVersion;
  frame.setRange(5, sshDataHeaderSize, _decodeId(tunnelId));
  frame.setRange(sshDataHeaderSize, frame.length, data);
  return frame;
}

SshDataFrame decodeSshData(List<int> raw) {
  if (raw.length < sshDataHeaderSize) {
    throw const ProtocolException('SSH data frame is shorter than its header');
  }
  final bytes = Uint8List.fromList(raw);
  final view = ByteData.sublistView(bytes);
  if (view.getUint32(0) != _sshMagic || bytes[4] != _frameVersion) {
    throw const ProtocolException('invalid SSH data frame');
  }
  final data = Uint8List.sublistView(bytes, sshDataHeaderSize);
  _validatePayload(data, sshDataMaxSize, 'SSH data');
  return SshDataFrame(
    tunnelId: _encodeHex(Uint8List.sublistView(bytes, 5, sshDataHeaderSize)),
    data: Uint8List.fromList(data),
  );
}

void _validatePayload(List<int> data, int maximum, String label) {
  if (data.isEmpty) {
    throw ProtocolException('$label must not be empty');
  }
  if (data.length > maximum) {
    throw ProtocolException('$label exceeds $maximum bytes');
  }
}

Uint8List _decodeId(String value) {
  if (!RegExp(r'^[0-9a-f]{32}$').hasMatch(value)) {
    throw const ProtocolException(
      'ID must be 32 lowercase hexadecimal characters',
    );
  }
  final result = Uint8List(_idBytes);
  for (var i = 0; i < result.length; i++) {
    result[i] = int.parse(value.substring(i * 2, i * 2 + 2), radix: 16);
  }
  return result;
}

String _encodeHex(List<int> value) =>
    value.map((byte) => byte.toRadixString(16).padLeft(2, '0')).join();
