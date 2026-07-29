import 'package:flutter_test/flutter_test.dart';
import 'package:p2peer_client/presentation/p2peer_theme.dart';

void main() {
  test('theme keeps the P2PeeR visual identity', () {
    final theme = buildP2PeerTheme();
    expect(theme.useMaterial3, isTrue);
    expect(
      theme.scaffoldBackgroundColor.toARGB32(),
      P2PeerColors.canvas.toARGB32(),
    );
  });
}
