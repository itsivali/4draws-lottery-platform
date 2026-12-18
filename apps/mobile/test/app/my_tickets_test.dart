import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';

import '../support/app_harness.dart';
import '../support/fake_backend.dart';
import '../support/fixtures.dart';
import '../support/fonts.dart';
import '../support/journeys.dart';

Future<void> openMyTickets(WidgetTester t) async {
  await pumpApp(t, FakeBackend()..tickets.addAll(sampleTickets()), size: const Size(390, 2400));
  await t.tap(find.text('Tickets').last);
  await t.pumpAndSettle();
  await t.tap(find.widgetWithText(TextButton, 'My tickets'));
  await t.pumpAndSettle();
}

void main() {
  setUpAll(loadAppFonts);

  testWidgets('My tickets sums up what is in play and won, and every ticket shows its four raffle numbers', (t) async {
    await openMyTickets(t);
    expect(find.text('3'), findsOneWidget, reason: 'three tickets');
    expect(find.text('2'), findsOneWidget, reason: 'two still in a draw');
    expect(find.text('KES 188'), findsOneWidget, reason: 'won so far');
    for (final draw in ['DAILY', 'WEEKLY', 'MONTHLY', 'QUARTERLY']) {
      expect(
        find.textContaining('$draw · '),
        findsNWidgets(3),
        reason: 'each ticket names its $draw raffle number and its day',
      );
    }
    expect(find.text('RAFFLE NUMBERS'), findsNWidgets(3));
    expect(find.text('UNIQUE TICKET NUMBER'), findsNWidgets(3), reason: 'each with its own permanent number');
    expect(find.text('View ticket'), findsNWidgets(3));
    expect(find.text('Won KES 188'), findsOneWidget, reason: 'on the header');
    expect(find.text('Won'), findsNWidgets(2), reason: 'the filter, and the daily raffle number that won');
    expect(find.text('Fri 11 Dec · 1 ticket'), findsOneWidget, reason: 'grouped by the day they were bought');
  });

  testWidgets('the filters show the tickets in play, those that won, and those all drawn', (t) async {
    await openMyTickets(t);
    await t.tap(find.widgetWithText(ChoiceChip, 'Won'));
    await t.pumpAndSettle();
    expect(find.text('R0W9-DM57-Q066'), findsOneWidget);
    expect(find.text('K7QM-W2ZD-9XHT'), findsNothing);
    await t.tap(find.widgetWithText(ChoiceChip, 'In play'));
    await t.pumpAndSettle();
    expect(find.text('K7QM-W2ZD-9XHT'), findsOneWidget);
    expect(find.text('R0W9-DM57-Q066'), findsOneWidget, reason: 'it won one draw and is still in three');
    expect(find.text('3HZE-1T8V-PMA4'), findsNothing);
    await t.tap(find.widgetWithText(ChoiceChip, 'All drawn'));
    await t.pumpAndSettle();
    expect(find.text('3HZE-1T8V-PMA4'), findsOneWidget);
    expect(find.text('Completed'), findsOneWidget, reason: 'all four of its draws are drawn');
  });

  testWidgets('a ticket lists its four draws with their periods and when each is drawn', (t) async {
    await openMyTickets(t);
    await t.tap(find.text('R0W9-DM57-Q066'));
    await t.pumpAndSettle();
    expect(find.text('Where each draw stands'), findsOneWidget);
    expect(find.text('Won prize 1 · KES 188'), findsOneWidget);
    // the fixture's ticket has digital draws still open: it is not described as holding four different numbers
    expect(find.textContaining('Four different raffle numbers'), findsNothing);
    expect(
      find.textContaining('raffle numbers given. A digital draw gives its number when its entries close'),
      findsOneWidget,
    );
    expect(
      find.bySemanticsLabel(RegExp('Results published. All done')),
      findsWidgets,
      reason: 'the won draw is published',
    );
    expect(find.textContaining('drawn on Mon 14 Dec, 9:00'), findsOneWidget, reason: 'the weekly draw, after Sunday');
    expect(find.text('1 Oct – 31 Dec 2026'), findsOneWidget);
  });

  testWidgets('a physical draw shows the ticket its raffle number, and no result before approval (ADR 0060)', (
    t,
  ) async {
    final ticket = ticketJson(id: 'ticket-p', number: 'P4YS-1CAL-0001');
    final draws = ticket['draws']! as List<Map<String, Object?>>;
    draws[0] = {
      ...draws[0],
      'draw_status': 'conducted',
      'draw_id': 'd-phys',
      'selection_method': 'physical',
      'entry_no': 1247,
      'entry_ref': '001247',
      'won': false,
    };
    await pumpApp(t, FakeBackend()..tickets.add(ticket), size: const Size(390, 2400));
    await t.tap(find.text('Tickets').last);
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(TextButton, 'My tickets'));
    await t.pumpAndSettle();
    expect(find.text('P4YS-1CAL-0001'), findsOneWidget);
    expect(find.text('001247'), findsOneWidget, reason: 'the number on its slip, as the daily raffle number');
    expect(find.textContaining('Not a winner'), findsNothing, reason: 'never "not a winner" before approval');
    await t.tap(find.text('P4YS-1CAL-0001'));
    await t.pumpAndSettle();
    expect(find.text('Drawn · results being approved'), findsWidgets, reason: 'never "not a winner" before approval');
    expect(find.textContaining('not a winner'), findsNothing);
    expect(
      find.text('001247'),
      findsOneWidget,
      reason: 'the raffle number is on the ticket once, not repeated below it',
    );
    expect(
      find.bySemanticsLabel(RegExp('Slips checked · authorised, Drawn live, Results published. Now: Drawn live')),
      findsOneWidget,
    );
    expect(find.textContaining('live by a presenter'), findsOneWidget);
  });

  testWidgets(
    'a ticket sold with four physical draws says it holds four different numbers, given at purchase (ADR 0062)',
    (t) async {
      final ticket = ticketJson(id: 'ticket-4', number: 'F0UR-D1FF-0001');
      final draws = ticket['draws']! as List<Map<String, Object?>>;
      for (final (i, d) in draws.indexed) {
        draws[i] = {...d, 'selection_method': 'physical', 'entry_no': i + 1, 'entry_ref': '00000${i + 1}'};
      }
      ticket['four_different'] = true;
      ticket['numbered_at_purchase'] = true;
      await pumpApp(t, FakeBackend()..tickets.add(ticket), size: const Size(390, 2400));
      await t.tap(find.text('Tickets').last);
      await t.pumpAndSettle();
      await t.tap(find.widgetWithText(TextButton, 'My tickets'));
      await t.pumpAndSettle();
      await t.tap(find.text('F0UR-D1FF-0001'));
      await t.pumpAndSettle();
      expect(
        find.textContaining('Four different raffle numbers, all given when you bought the ticket.'),
        findsOneWidget,
      );
    },
  );

  // §8.5: the whole ticket page (the ticket, what its numbers are, where each draw stands) on a small phone at 200%
  // text: nothing overflows and no text is cut off, down to the last draw.
  testWidgets('the ticket page fits a small phone at 200% text, with nothing cut off', (t) async {
    await pumpApp(t, FakeBackend()..tickets.addAll(sampleTickets()), size: const Size(320, 900), textScale: 2);
    await t.tap(find.text('Tickets').last);
    await t.pumpAndSettle();
    await tapVisible(t, find.widgetWithText(TextButton, 'My tickets'));
    await t.pumpAndSettle();
    await tapVisible(t, find.text('R0W9-DM57-Q066'));
    await t.pumpAndSettle();
    expect(find.text('Where each draw stands', skipOffstage: false), findsOneWidget);
    final cut = <String>{};
    void collect() {
      for (final e in find.byType(RichText).evaluate()) {
        final p = e.renderObject! as RenderParagraph;
        if (p.didExceedMaxLines) cut.add(p.text.toPlainText());
      }
    }

    collect();
    await t.scrollUntilVisible(find.text('Quarterly draw'), 300, scrollable: find.byType(Scrollable).last);
    await t.pumpAndSettle();
    collect();
    expect(t.takeException(), isNull);
    expect(cut, isEmpty);
  });
}
