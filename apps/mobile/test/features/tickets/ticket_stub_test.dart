import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:lottery_mobile/app/theme/theme.dart';
import 'package:lottery_mobile/core/api/json.dart';
import 'package:lottery_mobile/features/tickets/domain/ticket_models.dart';
import 'package:lottery_mobile/features/tickets/presentation/widgets/purchased_tickets.dart';
import 'package:lottery_mobile/features/tickets/presentation/widgets/ticket_stub.dart';

import '../../support/fixtures.dart';
import '../../support/fonts.dart';

/// A ticket bought at 15:34 EAT on Wednesday 16 December 2026 (12:34 UTC), in a physical daily draw with its slip
/// number and digital draws whose entries are not numbered yet.
Ticket wednesdayTicket({Map<String, Object?>? contributions}) {
  final json = ticketJson(number: '7K2M-9P4X-3D8Q');
  json['purchased_at'] = '2026-12-16T12:34:56.789Z';
  json['purchase_date'] = '2026-12-16';
  final draws = json['draws']! as List<Map<String, Object?>>;
  draws[0] = {...draws[0], 'selection_method': 'physical', 'entry_no': 4281, 'entry_ref': '004281'};
  if (contributions == null) {
    json.remove('jackpot_contributions');
  } else {
    json['jackpot_contributions'] = contributions;
  }
  return Ticket.fromJson(JsonObject(json));
}

Future<void> pumpIn(WidgetTester t, Widget child, {Size size = const Size(390, 1400), double textScale = 1}) async {
  t.view.physicalSize = size;
  t.view.devicePixelRatio = 1;
  addTearDown(t.view.reset);
  final router = GoRouter(
    routes: [
      GoRoute(
        path: '/',
        builder: (_, _) => Scaffold(
          body: MediaQuery.withClampedTextScaling(
            minScaleFactor: textScale,
            maxScaleFactor: textScale,
            child: SingleChildScrollView(padding: const EdgeInsets.all(16), child: child),
          ),
        ),
      ),
      GoRoute(path: '/tickets/:id', builder: (_, s) => Text('ticket ${s.pathParameters['id']}')),
    ],
  );
  await t.pumpWidget(MaterialApp.router(theme: buildTheme(), routerConfig: router));
  await t.pumpAndSettle();
}

void main() {
  setUpAll(loadAppFonts);

  testWidgets('the full ticket: its raffle number, when it was bought in Nairobi time, its price, what it gave each '
      'jackpot and its four draw entries', (t) async {
    await pumpIn(t, TicketStub(ticket: wednesdayTicket(contributions: contributionsJson())));
    expect(find.text('RAFFLE TICKET NUMBER'), findsOneWidget);
    expect(find.text('7K2M-9P4X-3D8Q'), findsOneWidget, reason: 'the whole number, never cut');
    expect(find.text('PURCHASED'), findsOneWidget);
    expect(find.text('Wednesday, 16 December 2026'), findsOneWidget, reason: "the Nairobi day's weekday");
    expect(find.text('3:34 PM EAT'), findsOneWidget, reason: '12:34 UTC is 15:34 in Nairobi');
    expect(find.text('KES 50'), findsOneWidget);
    expect(find.text('JACKPOT CONTRIBUTIONS FROM THIS TICKET'), findsOneWidget);
    for (final (draw, kes) in [('Daily', 5), ('Weekly', 3), ('Monthly', 2), ('Quarterly', 1)]) {
      expect(find.text('KES $kes'), findsOneWidget, reason: '$draw jackpot');
      expect(find.text(draw), findsNWidgets(2), reason: 'a contribution and a draw entry');
    }
    expect(find.text('4 DRAW ENTRIES'), findsOneWidget);
    expect(find.text('Entry 004281'), findsOneWidget, reason: 'the draw-entry number given');
    expect(find.text('Entry no. pending'), findsNWidgets(3), reason: 'none invented for the other three');
    expect(find.textContaining('does not guarantee a prize'), findsOneWidget);
    // nothing of the rest of the split
    for (final word in ['charity', 'Charity', 'operator', 'Operator', 'company', 'Company', '%']) {
      expect(find.textContaining(word), findsNothing, reason: word);
    }
    expect(find.bySemanticsLabel('Raffle ticket number 7 K 2 M   9 P 4 X   3 D 8 Q'), findsOneWidget);
    expect(find.bySemanticsLabel(RegExp('Draw-entry number 0 0 4 2 8 1')), findsOneWidget);
    expect(find.byTooltip('Copy ticket number'), findsOneWidget);
  });

  testWidgets('a ticket from a server that does not send contributions still shows, without the jackpot figures', (
    t,
  ) async {
    await pumpIn(t, TicketStub(ticket: wednesdayTicket()));
    expect(find.text('7K2M-9P4X-3D8Q'), findsOneWidget);
    expect(find.text('JACKPOT CONTRIBUTIONS FROM THIS TICKET'), findsNothing);
    expect(find.text('4 DRAW ENTRIES'), findsOneWidget);
  });

  testWidgets('in a list the ticket is short: number, when bought and its draws', (t) async {
    await pumpIn(t, TicketStub(ticket: wednesdayTicket(contributions: contributionsJson()), compact: true));
    expect(find.text('7K2M-9P4X-3D8Q'), findsOneWidget);
    expect(find.text('Wed 16 Dec 2026 · 3:34 PM EAT · KES 50'), findsOneWidget);
    expect(find.text('4 DRAW ENTRIES'), findsOneWidget);
    expect(find.text('JACKPOT CONTRIBUTIONS FROM THIS TICKET'), findsNothing);
  });

  testWidgets('on a small phone at large text the ticket does not overflow', (t) async {
    for (final compact in [false, true]) {
      await pumpIn(
        t,
        TicketStub(
          ticket: wednesdayTicket(contributions: contributionsJson()),
          compact: compact,
        ),
        size: const Size(320, 2400),
        textScale: 1.6,
      );
      expect(t.takeException(), isNull);
      expect(find.text('7K2M-9P4X-3D8Q'), findsOneWidget);
    }
  });

  testWidgets('one ticket bought shows as the full ticket', (t) async {
    final ticket = wednesdayTicket(contributions: contributionsJson());
    await pumpIn(t, PurchasedTickets(tickets: [ticket], entries: EntryCounts.of([ticket]), paidKes: 50));
    expect(find.text('RAFFLE TICKET NUMBER'), findsOneWidget);
    expect(find.text('JACKPOT CONTRIBUTIONS FROM THIS TICKET'), findsOneWidget);
    expect(find.text('Total draw participations'), findsNothing);
  });

  testWidgets('three tickets bought: how many, what was paid, when, the entries in each draw and every number', (
    t,
  ) async {
    final p = TicketPurchase.fromJson(
      JsonObject(
        purchaseJson(
          tickets: [
            ticketJson(id: 'a', number: 'AAAA-AAAA-AAA1'),
            ticketJson(id: 'b', number: 'BBBB-BBBB-BBB2'),
            ticketJson(id: 'c', number: 'CCCC-CCCC-CCC3'),
          ],
        ),
      ),
    );
    await pumpIn(t, PurchasedTickets(tickets: p.tickets, entries: p.entryCounts, paidKes: p.totalKes));
    expect(find.text('3 tickets purchased'), findsOneWidget);
    expect(find.text('Paid KES 150'), findsOneWidget);
    expect(find.text('Monday, 26 October 2026 · 10:00 AM EAT'), findsOneWidget);
    expect(find.text('3 entries'), findsNWidgets(4), reason: 'three in each of the four draws');
    expect(find.text('12'), findsOneWidget, reason: 'twelve participations in all');
    for (final n in ['AAAA-AAAA-AAA1', 'BBBB-BBBB-BBB2', 'CCCC-CCCC-CCC3']) {
      expect(find.text(n), findsOneWidget);
    }
    expect(find.textContaining('not a guaranteed prize'), findsOneWidget);
    await t.tap(find.text('BBBB-BBBB-BBB2'));
    await t.pumpAndSettle();
    expect(find.text('ticket b'), findsOneWidget, reason: 'each ticket opens in full');
  });
}
