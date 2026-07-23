import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:p2peer_core_bridge_example/main.dart';

void main() {
  testWidgets('shows Core bridge example', (tester) async {
    await tester.pumpWidget(const MaterialApp(home: CoreExample()));
    expect(find.text('P2PeeR Core Bridge'), findsOneWidget);
    expect(find.text('Core not created'), findsOneWidget);
  });
}
