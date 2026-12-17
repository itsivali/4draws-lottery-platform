import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:lottery_mobile/app/theme/theme.dart';
import 'package:lottery_mobile/core/api/json.dart';
import 'package:lottery_mobile/features/draws/presentation/jackpot_amounts.dart';
import 'package:lottery_mobile/features/draws/presentation/jackpots_panel.dart';
import 'package:lottery_mobile/features/tickets/domain/ticket_models.dart';

import '../../support/fixtures.dart';
import '../../support/fonts.dart';

List<Jackpot> jackpots([List<Map<String, Object?>>? json]) => [
  for (final j in json ?? jackpotsJson()) Jackpot.fromJson(JsonObject(j)),
];

Future<void> pumpIn(WidgetTester t, Widget child, {double width = 390, double textScale = 1}) async {
  t.view.physicalSize = Size(width, 1600);
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  await t.pumpWidget(
    MaterialApp(
      theme: buildTheme(),
      home: Scaffold(
        body: MediaQuery.withClampedTextScaling(
          minScaleFactor: textScale,
          maxScaleFactor: textScale,
          child: SingleChildScrollView(padding: const EdgeInsets.all(16), child: child),
        ),
      ),
    ),
  );
  await t.pumpAndSettle();
}

void main() {
  setUpAll(loadAppFonts);

  testWidgets('the four draws in order, each with the amount the server reports', (t) async {
    await pumpIn(t, JackpotAmounts(jackpots: jackpots()));
    final labels = ['DAILY', 'WEEKLY', 'MONTHLY', 'QUARTERLY'];
    final amounts = ['KES 12,500', 'KES 48,000', 'KES 150,000', 'KES 420,000'];
    for (final (i, l) in labels.indexed) {
      expect(find.text(l), findsOneWidget);
      expect(find.text(amounts[i]), findsOneWidget);
      // each amount sits under its own draw's name
      expect(t.getTopLeft(find.text(amounts[i])).dy, greaterThan(t.getTopLeft(find.text(l)).dy));
      expect(t.getTopLeft(find.text(amounts[i])).dx, t.getTopLeft(find.text(l)).dx);
    }
    // the amount is the most prominent text in its tile
    final label = t.widget<Text>(find.text('DAILY')).style!.fontSize!;
    final spans = (t.widget<Text>(find.text('KES 12,500')).textSpan! as TextSpan).children!.cast<TextSpan>();
    expect(spans.map((s) => s.text), ['KES ', '12,500']);
    expect(spans.last.style!.fontSize!, greaterThan(label));
    expect(spans.last.style!.fontSize!, greaterThan(spans.first.style!.fontSize!));
  });

  testWidgets('the server order does not matter: each amount stays with its own draw', (t) async {
    await pumpIn(t, JackpotAmounts(jackpots: jackpots().reversed.toList()));
    Offset at(String s) => t.getTopLeft(find.text(s));
    // daily first (top left), quarterly last (bottom right), each amount directly under its own name
    expect(at('DAILY').dy, lessThan(at('QUARTERLY').dy));
    expect(at('DAILY').dx, lessThan(at('WEEKLY').dx));
    for (final (l, a) in [
      ('DAILY', 'KES 12,500'),
      ('WEEKLY', 'KES 48,000'),
      ('MONTHLY', 'KES 150,000'),
      ('QUARTERLY', 'KES 420,000'),
    ]) {
      expect(at(a).dx, at(l).dx);
      expect(at(a).dy - at(l).dy, inInclusiveRange(1, 40));
    }
  });

  testWidgets('only the amounts: no ticket price, no share of it, no percentages, no bars', (t) async {
    await pumpIn(t, JackpotAmounts(jackpots: jackpots()));
    expect(find.textContaining('a ticket'), findsNothing);
    expect(find.textContaining('+KES'), findsNothing);
    expect(find.textContaining('%'), findsNothing);
    expect(find.textContaining('KES 50'), findsNothing);
    expect(find.textContaining('closes'), findsNothing);
    expect(find.textContaining('adds to'), findsNothing);
    expect(find.byType(LinearProgressIndicator), findsNothing);
    expect(find.byType(CircularProgressIndicator), findsNothing);
  });

  testWidgets('a draw the server did not report says so: never KES 0, never another draw\'s amount', (t) async {
    final json = jackpotsJson()..removeWhere((j) => j['draw_type'] == 'weekly');
    await pumpIn(t, JackpotAmounts(jackpots: jackpots(json)));
    expect(find.text('WEEKLY'), findsOneWidget);
    expect(find.text(JackpotAmounts.unavailable), findsOneWidget);
    expect(find.text('KES 0'), findsNothing);
    expect(find.text('KES 48,000'), findsNothing);
    expect(t.getTopLeft(find.text(JackpotAmounts.unavailable)).dx, t.getTopLeft(find.text('WEEKLY')).dx);
    expect(find.bySemanticsLabel('Weekly jackpot, Not available'), findsOneWidget);
  });

  testWidgets('a screen reader hears each draw with its amount', (t) async {
    final handle = t.ensureSemantics();
    await pumpIn(t, JackpotAmounts(jackpots: jackpots()));
    expect(find.bySemanticsLabel('Daily jackpot, KES 12,500'), findsOneWidget);
    expect(find.bySemanticsLabel('Quarterly jackpot, KES 420,000'), findsOneWidget);
    handle.dispose();
  });

  testWidgets('two a row on a phone, four on a wide screen, one at large text on a small phone', (t) async {
    Future<int> perRow(double width, double scale) async {
      await pumpIn(
        t,
        JackpotAmounts(jackpots: jackpots()),
        width: width,
        textScale: scale,
      );
      final y = t.getTopLeft(find.text('DAILY')).dy;
      return ['DAILY', 'WEEKLY', 'MONTHLY', 'QUARTERLY'].where((l) => t.getTopLeft(find.text(l)).dy == y).length;
    }

    expect(await perRow(390, 1), 2);
    expect(await perRow(1200, 1), 4);
    expect(await perRow(320, 2), 1);
  });

  for (final (width, scale) in [(320.0, 1.0), (320.0, 2.0), (390.0, 1.3), (390.0, 2.0)]) {
    testWidgets('large jackpots fit without overflow at ${width.toInt()} px, text ×$scale', (t) async {
      final json = [for (final j in jackpotsJson()) j..['jackpot_kes'] = 123456789];
      await pumpIn(
        t,
        JackpotsPanel(jackpots: jackpots(json)),
        width: width,
        textScale: scale,
      );
      expect(t.takeException(), isNull);
      expect(find.text('KES 123,456,789'), findsNWidgets(4));
      for (final e in find.text('KES 123,456,789').evaluate()) {
        final box = e.renderObject! as RenderBox;
        final right = box.localToGlobal(Offset(box.size.width, 0)).dx;
        expect(right, lessThanOrEqualTo(width), reason: 'the amount is not cut off at the screen edge');
      }
    });
  }

  testWidgets('the Draws page panel is headed Jackpots and shows the same amounts', (t) async {
    await pumpIn(t, JackpotsPanel(jackpots: jackpots()));
    expect(find.text('Jackpots'), findsOneWidget);
    expect(find.text('KES 420,000'), findsOneWidget);
    expect(find.textContaining('a ticket'), findsNothing);
  });
}
