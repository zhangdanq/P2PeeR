import 'dart:typed_data';

import 'package:p2peer_protocol/p2peer_protocol.dart';
import 'package:test/test.dart';

void main() {
  const id = '00112233445566778899aabbccddeeff';

  test('envelope omits empty optional fields', () {
    final raw = const Envelope(
      type: controlHelloType,
      payload: {'role': 'desktop'},
    ).encode();
    expect(raw, '{"type":"control.hello","payload":{"role":"desktop"}}');
    expect(Envelope.decode(raw).payloadAsMap()['role'], 'desktop');
  });

  test('file chunk round trips with Go-compatible header', () {
    final encoded = encodeFileChunk(id, 0x0102030405060708, [1, 2, 3]);
    expect(encoded.sublist(0, 5), [0x50, 0x32, 0x50, 0x46, 1]);
    final decoded = decodeFileChunk(encoded);
    expect(decoded.transferId, id);
    expect(decoded.offset, 0x0102030405060708);
    expect(decoded.data, Uint8List.fromList([1, 2, 3]));
  });

  test('SSH frame round trips with Go-compatible header', () {
    final encoded = encodeSshData(id, [0x53, 0x53, 0x48]);
    expect(encoded.sublist(0, 5), [0x50, 0x32, 0x50, 0x53, 1]);
    final decoded = decodeSshData(encoded);
    expect(decoded.tunnelId, id);
    expect(decoded.data, Uint8List.fromList([0x53, 0x53, 0x48]));
  });

  test('rejects non-canonical IDs and oversized SSH data', () {
    expect(
      () => encodeSshData(id.toUpperCase(), [1]),
      throwsA(isA<ProtocolException>()),
    );
    expect(
      () => encodeSshData(id, List.filled(sshDataMaxSize + 1, 1)),
      throwsA(isA<ProtocolException>()),
    );
  });
}
