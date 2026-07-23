import 'package:flutter_test/flutter_test.dart';
import 'package:p2peer_mobile/main.dart';

void main() {
  testWidgets('shows the P2PeeR login screen', (tester) async {
    await tester.pumpWidget(const P2peerMobileApp());

    expect(find.text('连接你的私有网络'), findsOneWidget);
    expect(find.text('账号'), findsOneWidget);
    expect(find.text('密码'), findsOneWidget);
    expect(find.text('进入 P2PeeR'), findsOneWidget);
  });
}
