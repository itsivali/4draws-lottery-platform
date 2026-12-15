import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:lottery_mobile/app/theme/theme.dart';
import 'package:lottery_mobile/core/api/json.dart';
import 'package:lottery_mobile/features/tickets/domain/ticket_models.dart';
import 'package:lottery_mobile/features/tickets/presentation/jackpot_split.dart';

import '../support/fixtures.dart';

void main() {
  test('shares in basis points read as percentages', () {
    expect(
      [percentOf(7500), percentOf(2500), percentOf(7550), percentOf(7505), percentOf(10000)],
      ['75%', '25%', '75.5%', '75.05%', '100%'],
    );
  });

  testWidgets('the explanation shows where every shilling of a ticket goes and what a draw pays out', (tester) async {
    final board = JackpotBoard.fromJson(JsonObject(jackpotBoardJson()));
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(),
        home: Scaffold(body: JackpotSplitView(board: board)),
      ),
    );
    expect(find.text('Where the money comes from'), findsOneWidget);
    for (final (label, kes) in [
      ('Daily jackpot', 'KES 5'),
      ('Weekly jackpot', 'KES 3'),
      ('Monthly jackpot', 'KES 2'),
      ('Quarterly jackpot', 'KES 1'),
      ('Charity', 'KES 15'),
      ('The company, to run the game', 'KES 24'),
      ('A ticket', 'KES 50'),
    ]) {
      expect(
        find.descendant(
          of: find.ancestor(of: find.text(label), matching: find.byType(Row)),
          matching: find.text(kes),
        ),
        findsOneWidget,
        reason: label,
      );
    }
    expect(find.textContaining('75% of that jackpot is shared by its winners'), findsOneWidget);
    expect(find.textContaining('25% goes to the company'), findsOneWidget);
  });
}
