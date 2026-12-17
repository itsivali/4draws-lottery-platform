import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:lottery_mobile/core/widgets/app_card.dart';
import 'package:lottery_mobile/core/widgets/skeleton.dart';

import '../support/app_harness.dart';
import '../support/fake_backend.dart';
import '../support/fixtures.dart';
import '../support/fonts.dart';
import '../support/journeys.dart';

/// The Jackpots card on Home shows the four jackpots' amounts and nothing about where a ticket's money goes; the ticket
/// price is on its buy button and on the Tickets page, where tickets are bought (owner, 2026-12-17).
void main() {
  setUpAll(loadAppFonts);

  Finder inCard(Finder f) => find.descendant(of: find.widgetWithText(AppCard, 'Jackpots'), matching: f);

  testWidgets('the card: four draws and their amounts, no allocation, the price on the buy button only', (t) async {
    final b = FakeBackend();
    await pumpApp(t, b);
    for (final (l, a) in [
      ('DAILY', 'KES 12,500'),
      ('WEEKLY', 'KES 48,000'),
      ('MONTHLY', 'KES 150,000'),
      ('QUARTERLY', 'KES 420,000'),
    ]) {
      expect(inCard(find.text(l)), findsOneWidget);
      expect(inCard(find.text(a)), findsOneWidget);
    }
    expect(inCard(find.textContaining('a ticket')), findsNothing, reason: 'no "+KES 5 a ticket"');
    expect(inCard(find.textContaining('+KES')), findsNothing);
    expect(
      inCard(find.textContaining('KES 50')),
      findsOneWidget,
      reason: 'the ticket price is on the buy button and nowhere else in the card',
    );
    expect(inCard(find.textContaining('%')), findsNothing);
    expect(inCard(find.textContaining('adds to all four')), findsNothing);
    expect(inCard(find.byType(LinearProgressIndicator)), findsNothing);
    expect(inCard(find.widgetWithText(FilledButton, 'Buy tickets · KES 50 each')), findsOneWidget);
    expect(b.requests.where((r) => r.url.path == '/v1/jackpots'), hasLength(1), reason: 'one read, not one a build');
  });

  testWidgets('the ticket price is shown where tickets are bought, from the server', (t) async {
    await pumpApp(t, FakeBackend());
    await tapVisible(t, find.widgetWithText(FilledButton, 'Buy tickets · KES 50 each'));
    await t.pumpAndSettle();
    expect(find.text('KES 50 a ticket'), findsOneWidget);
    expect(find.widgetWithText(FilledButton, 'Buy a ticket · KES 50'), findsOneWidget);
  });

  testWidgets('while loading: a placeholder, never KES 0', (t) async {
    final b = FakeBackend()..jackpotsGate = Completer<void>();
    await pumpApp(t, b, settle: false);
    await pumpUntilFound(t, find.widgetWithText(AppCard, 'Jackpots'));
    expect(inCard(find.byType(SkeletonLines)), findsOneWidget);
    expect(inCard(find.text('KES 0')), findsNothing);
    expect(inCard(find.text('DAILY')), findsNothing);
    b.jackpotsGate!.complete();
    await t.pumpAndSettle();
    expect(inCard(find.text('KES 420,000')), findsOneWidget);
  });

  testWidgets('when the jackpots cannot be read: an error with a retry, no amounts', (t) async {
    final b = FakeBackend()..jackpotsFail = true;
    await pumpApp(t, b);
    expect(inCard(find.textContaining("Couldn't load the jackpots")), findsOneWidget);
    expect(inCard(find.textContaining('KES')), findsNothing);
    b.jackpotsFail = false;
    await tapVisible(t, inCard(find.text('Try again')));
    await t.pumpAndSettle();
    expect(inCard(find.text('KES 420,000')), findsOneWidget);
  });

  testWidgets('pulling to refresh shows the jackpots the server reports now', (t) async {
    final b = FakeBackend();
    await pumpApp(t, b);
    expect(inCard(find.text('KES 12,500')), findsOneWidget);
    b.jackpots = [
      for (final j in jackpotsJson())
        if (j['draw_type'] == 'daily') {...j, 'jackpot_kes': 13750} else j,
    ];
    await t.fling(find.byType(ListView).first, const Offset(0, 400), 1000);
    await t.pumpAndSettle();
    expect(inCard(find.text('KES 13,750')), findsOneWidget);
    expect(inCard(find.text('KES 12,500')), findsNothing);
  });

  testWidgets('a small phone at twice the text size: nothing overflows or is cut off', (t) async {
    final b = FakeBackend()..jackpots = [for (final j in jackpotsJson()) j..['jackpot_kes'] = 123456789];
    await pumpApp(t, b, size: const Size(320, 640), textScale: 2);
    await t.scrollUntilVisible(inCard(find.text('QUARTERLY')), 200, scrollable: find.byType(Scrollable).first);
    await t.pumpAndSettle();
    expect(t.takeException(), isNull);
    expect(inCard(find.text('KES 123,456,789')), findsNWidgets(4));
    for (final e in inCard(find.text('KES 123,456,789')).evaluate()) {
      final box = e.renderObject! as RenderBox;
      expect(box.localToGlobal(Offset(box.size.width, 0)).dx, lessThanOrEqualTo(320));
    }
  });
}
