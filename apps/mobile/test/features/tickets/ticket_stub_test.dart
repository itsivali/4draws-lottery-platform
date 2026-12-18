import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';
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

/// A ticket whose four draws are all physical, numbered at payment (as the server sends them, out of order).
Ticket physicalTicket({String number = '119S-E1TE-2CRB', String id = 'ticket-1', List<String>? refs}) {
  final r = refs ?? ['000184', '001297', '000053', '001527'];
  final json = ticketJson(id: id, number: number);
  json['purchased_at'] = '2026-12-16T16:48:00Z';
  json['purchase_date'] = '2026-12-16';
  final draws = [...(json['draws']! as List<Map<String, Object?>>)];
  for (final (i, d) in draws.indexed) {
    draws[i] = {...d, 'selection_method': 'physical', 'entry_no': int.parse(r[i]), 'entry_ref': r[i]};
  }
  json['draws'] = draws.reversed.toList();
  return Ticket.fromJson(JsonObject(json));
}

void main() {
  setUpAll(loadAppFonts);

  testWidgets('the full ticket leads with its four raffle numbers, then its Unique Ticket Number, when it was bought, '
      'its price and, last and small, what it gave each jackpot', (t) async {
    await pumpIn(t, TicketStub(ticket: physicalTicket()));
    expect(find.text('4DRAWS RAFFLE TICKET'), findsOneWidget);
    expect(find.bySemanticsLabel('Ticket status: In play'), findsOneWidget);
    expect(find.text('YOUR FOUR RAFFLE NUMBERS'), findsOneWidget);
    expect(find.text('These are the numbers used in their respective draws.'), findsOneWidget);
    final labels = ['DAILY RAFFLE', 'WEEKLY RAFFLE', 'MONTHLY RAFFLE', 'QUARTERLY RAFFLE'];
    final refs = ['000184', '001297', '000053', '001527'];
    for (final (i, label) in labels.indexed) {
      expect(find.textContaining(label), findsOneWidget);
      expect(find.text(refs[i]), findsOneWidget, reason: 'the whole number, leading zeros kept');
      // each number sits in its own draw's block, under that draw's name
      final block = find.ancestor(of: find.text(refs[i]), matching: find.byType(Container)).first;
      expect(
        find.descendant(of: block, matching: find.textContaining(label)),
        findsOneWidget,
        reason: refs[i],
      );
    }
    // in draw order, whatever order the server sent: daily above (or left of) weekly, monthly, quarterly
    final daily = t.getTopLeft(find.text('000184')), quarterly = t.getTopLeft(find.text('001527'));
    expect(daily.dy < quarterly.dy || (daily.dy == quarterly.dy && daily.dx < quarterly.dx), isTrue);
    expect(find.text('Printed on a slip and called in the live draw'), findsNWidgets(4));
    for (final d in ['daily', 'weekly', 'monthly', 'quarterly']) {
      expect(find.byTooltip('Copy $d raffle number'), findsOneWidget);
    }
    expect(find.bySemanticsLabel(RegExp('^Daily raffle, .+, number 0 0 0 1 8 4')), findsOneWidget);
    expect(find.bySemanticsLabel(RegExp('^Weekly raffle, .+, number 0 0 1 2 9 7')), findsOneWidget);

    // the permanent number: below the four, whole, copyable, and said not to be a draw number
    expect(find.text('UNIQUE TICKET NUMBER'), findsOneWidget);
    expect(find.text('119S-E1TE-2CRB'), findsOneWidget);
    expect(find.textContaining('It is not used as a draw number.'), findsOneWidget);
    expect(find.byTooltip('Copy unique ticket number'), findsOneWidget);
    expect(find.bySemanticsLabel('Unique ticket number 1 1 9 S   E 1 T E   2 C R B'), findsOneWidget);
    expect(t.getTopLeft(find.text('UNIQUE TICKET NUMBER')).dy, greaterThan(t.getTopLeft(find.text('001527')).dy));

    // bought 16:48 UTC = 7:48 PM in Nairobi, whatever the device's zone
    expect(find.text('PURCHASED'), findsOneWidget);
    expect(find.text('Wednesday, 16 December 2026'), findsOneWidget);
    expect(find.text('7:48 PM EAT'), findsOneWidget);
    expect(find.text('TICKET PRICE'), findsOneWidget);
    expect(find.text('KES 50'), findsOneWidget);

    // the contributions: secondary, below the purchase, as "+KES n"
    expect(find.text('THIS TICKET CONTRIBUTES TO THE JACKPOTS'), findsOneWidget);
    for (final (draw, kes) in [('Daily', 5), ('Weekly', 3), ('Monthly', 2), ('Quarterly', 1)]) {
      expect(find.text('$draw: +KES $kes'), findsOneWidget);
    }
    expect(
      t.getTopLeft(find.text('THIS TICKET CONTRIBUTES TO THE JACKPOTS')).dy,
      greaterThan(t.getTopLeft(find.text('PURCHASED')).dy),
    );
    final numberSize = t.getSize(find.text('000184')).height;
    expect(t.getSize(find.text('Daily: +KES 5')).height, lessThan(numberSize), reason: 'the money is smaller');
    expect(find.textContaining('Each raffle number belongs to its respective draw.'), findsOneWidget);
    expect(find.textContaining('does not guarantee a prize'), findsOneWidget);
    // nothing of the rest of the split
    for (final word in ['charity', 'Charity', 'operator', 'Operator', 'company', 'Company', '%']) {
      expect(find.textContaining(word), findsNothing, reason: word);
    }
  });

  testWidgets('a digital draw not yet numbered says so and invents nothing', (t) async {
    await pumpIn(t, TicketStub(ticket: wednesdayTicket(contributions: contributionsJson())));
    expect(find.text('004281'), findsOneWidget, reason: 'the physical daily draw numbered it at payment');
    expect(find.text('Entry number pending'), findsNWidgets(3), reason: 'none invented for the other three');
    expect(find.text('Number assigned when entries close'), findsNWidgets(3));
    expect(find.byTooltip('Copy weekly raffle number'), findsNothing);
    expect(find.bySemanticsLabel(RegExp(r'^Weekly raffle, .*, number pending')), findsOneWidget);
    expect(find.text('7K2M-9P4X-3D8Q'), findsOneWidget);
  });

  testWidgets('a digital draw\'s number shows once its entries close, as the server stored it', (t) async {
    final json = ticketJson();
    final draws = [...(json['draws']! as List<Map<String, Object?>>)];
    draws[1] = {...draws[1], 'draw_status': 'frozen', 'entry_no': 7, 'entry_ref': '000007'};
    json['draws'] = draws;
    await pumpIn(t, TicketStub(ticket: Ticket.fromJson(JsonObject(json))));
    expect(find.text('000007'), findsOneWidget);
    expect(find.text('Your entry number in the digital draw'), findsOneWidget);
  });

  testWidgets('a ticket from a server that does not send contributions still shows, without the jackpot figures', (
    t,
  ) async {
    await pumpIn(t, TicketStub(ticket: wednesdayTicket()));
    expect(find.text('7K2M-9P4X-3D8Q'), findsOneWidget);
    expect(find.text('THIS TICKET CONTRIBUTES TO THE JACKPOTS'), findsNothing);
    expect(find.text('YOUR FOUR RAFFLE NUMBERS'), findsOneWidget);
  });

  testWidgets('refunded, won, results pending and completed tickets say so on the header', (t) async {
    Ticket withStatuses(String status, {bool won = false, String ticketStatus = 'paid'}) {
      final json = ticketJson();
      json['status'] = ticketStatus;
      json['draws'] = [
        for (final (i, d) in (json['draws']! as List<Map<String, Object?>>).indexed)
          {
            ...d,
            'draw_status': status,
            if (won && i == 0) ...{'won': true, 'prize_rank': 1, 'prize_kes': 1250},
          },
      ];
      return Ticket.fromJson(JsonObject(json));
    }

    for (final (ticket, label) in [
      (withStatuses('open', ticketStatus: 'refunded'), 'Refunded'),
      (withStatuses('approved', won: true), 'Won KES 1,250'),
      (withStatuses('conducted'), 'Results pending'),
      (withStatuses('approved'), 'Completed'),
    ]) {
      await pumpIn(t, TicketStub(ticket: ticket));
      expect(find.bySemanticsLabel('Ticket status: $label'), findsOneWidget, reason: label);
    }
  });

  testWidgets('in a list the ticket is short: its state, four raffle numbers, Unique Ticket Number and when bought', (
    t,
  ) async {
    await pumpIn(t, TicketStub(ticket: physicalTicket(), compact: true, onTap: () {}));
    expect(find.text('RAFFLE NUMBERS'), findsOneWidget);
    for (final (label, ref) in [
      ('DAILY', '000184'),
      ('WEEKLY', '001297'),
      ('MONTHLY', '000053'),
      ('QUARTERLY', '001527'),
    ]) {
      expect(find.textContaining(label), findsOneWidget);
      expect(find.text(ref), findsOneWidget);
    }
    expect(find.text('UNIQUE TICKET NUMBER'), findsOneWidget);
    expect(find.text('119S-E1TE-2CRB'), findsOneWidget);
    expect(find.text('Wed 16 Dec 2026 · 7:48 PM EAT · KES 50'), findsOneWidget);
    expect(find.text('View ticket'), findsOneWidget);
    expect(find.text('THIS TICKET CONTRIBUTES TO THE JACKPOTS'), findsNothing);
    expect(t.getTopLeft(find.text('001527')).dy, lessThan(t.getTopLeft(find.text('119S-E1TE-2CRB')).dy));
  });

  testWidgets('on a small phone at large text, and on a wide screen, the ticket does not overflow', (t) async {
    for (final compact in [false, true]) {
      for (final (size, scale) in [
        (const Size(320, 3200), 1.6),
        (const Size(320, 2400), 1.0),
        (const Size(1000, 1600), 1.0),
      ]) {
        await pumpIn(
          t,
          TicketStub(ticket: physicalTicket(), compact: compact),
          size: size,
          textScale: scale,
        );
        expect(t.takeException(), isNull, reason: '$size at $scale');
        expect(find.text('119S-E1TE-2CRB'), findsOneWidget);
        expect(find.text('001527'), findsOneWidget);
      }
    }
  });

  testWidgets('one ticket bought shows as the full ticket', (t) async {
    final ticket = physicalTicket();
    await pumpIn(t, PurchasedTickets(tickets: [ticket], entries: EntryCounts.of([ticket]), paidKes: 50));
    expect(find.text('YOUR FOUR RAFFLE NUMBERS'), findsOneWidget);
    expect(find.text('UNIQUE TICKET NUMBER'), findsOneWidget);
    expect(find.text('THIS TICKET CONTRIBUTES TO THE JACKPOTS'), findsOneWidget);
    expect(find.text('Total draw participations'), findsNothing);
  });

  testWidgets('three tickets bought: how many, what was paid, when, the entries in each draw, and each ticket with '
      'its own four numbers', (t) async {
    final tickets = [
      physicalTicket(id: 'a', number: 'AAAA-AAAA-AAA1', refs: ['000184', '001297', '000053', '001527']),
      physicalTicket(id: 'b', number: 'BBBB-BBBB-BBB2', refs: ['000185', '001298', '000054', '001528']),
      physicalTicket(id: 'c', number: 'CCCC-CCCC-CCC3', refs: ['000186', '001299', '000055', '001529']),
    ];
    await pumpIn(t, PurchasedTickets(tickets: tickets, entries: EntryCounts.of(tickets), paidKes: 150));
    expect(find.text('3 tickets purchased'), findsOneWidget);
    expect(find.text('Paid KES 150'), findsOneWidget);
    expect(find.text('Wednesday, 16 December 2026 · 7:48 PM EAT'), findsOneWidget);
    for (final d in ['Daily', 'Weekly', 'Monthly', 'Quarterly']) {
      expect(find.text('$d raffle'), findsOneWidget);
    }
    expect(find.text('3 entries'), findsNWidgets(4), reason: 'three in each of the four draws');
    expect(find.text('12'), findsOneWidget, reason: 'twelve participations in all');
    for (final (n, refs) in [
      ('AAAA-AAAA-AAA1', ['000184', '001297', '000053', '001527']),
      ('BBBB-BBBB-BBB2', ['000185', '001298', '000054', '001528']),
      ('CCCC-CCCC-CCC3', ['000186', '001299', '000055', '001529']),
    ]) {
      expect(find.text(n), findsOneWidget);
      // each ticket's numbers are inside that ticket's own stub
      final stub = find.ancestor(of: find.text(n), matching: find.byType(TicketStub));
      for (final r in refs) {
        expect(
          find.descendant(of: stub, matching: find.text(r)),
          findsOneWidget,
          reason: '$n $r',
        );
      }
    }
    expect(find.textContaining('not a guaranteed prize'), findsOneWidget);
    await t.tap(find.text('BBBB-BBBB-BBB2'));
    await t.pumpAndSettle();
    expect(find.text('ticket b'), findsOneWidget, reason: 'each ticket opens in full');
  });

  testWidgets('a physical draw that fell back to the digital pick says so and keeps its raffle number', (t) async {
    final json = ticketJson(number: '119S-E1TE-2CRB');
    final draws = [...(json['draws']! as List<Map<String, Object?>>)];
    draws[0] = {
      ...draws[0],
      'draw_status': 'signed',
      'selection_method': 'physical',
      'fell_back': true,
      'entry_no': 184,
      'entry_ref': '000184',
    };
    json['draws'] = draws;
    await pumpIn(t, TicketStub(ticket: Ticket.fromJson(JsonObject(json))));
    expect(find.text('000184'), findsOneWidget, reason: 'the same raffle number');
    expect(find.text('Drawn digitally instead: the live draw could not go ahead'), findsOneWidget);
    expect(find.textContaining('To be drawn digitally'), findsOneWidget);
    expect(find.textContaining('Ready to draw'), findsNothing);
  });

  // §8.5: which draw a number belongs to matters as much as the number. At any size, nothing on the ticket is cut off
  // (no ellipsis, no clipped line): a draw label wraps and a number shrinks to fit instead (the label was once cut to
  // "DAILY RAFF…" on a phone and every other test passed).
  testWidgets('no text on the ticket is cut off on a small phone up to 200% text, or on a wide screen', (t) async {
    for (final compact in [false, true]) {
      for (final (size, scale) in [
        (const Size(320, 4000), 2.0),
        (const Size(320, 3200), 1.6),
        (const Size(360, 2400), 1.3),
        (const Size(320, 2400), 1.0),
        (const Size(1000, 1600), 1.0),
      ]) {
        await pumpIn(
          t,
          TicketStub(ticket: physicalTicket(), compact: compact),
          size: size,
          textScale: scale,
        );
        expect(t.takeException(), isNull, reason: '$size at $scale');
        final cut = <String>[];
        for (final e in find.descendant(of: find.byType(TicketStub), matching: find.byType(RichText)).evaluate()) {
          final p = e.renderObject! as RenderParagraph;
          if (p.didExceedMaxLines) cut.add(p.text.toPlainText());
        }
        expect(cut, isEmpty, reason: 'cut off at $size, ${scale}x, compact $compact');
        for (final ref in ['000184', '001297', '000053', '001527']) {
          expect(find.text(ref), findsOneWidget, reason: '$ref at $size, ${scale}x');
        }
      }
    }
  });

  // §8.5: a screen reader hears each raffle number as a raffle number of its draw, digit by digit, never as an amount
  // of money; and the Unique Ticket Number is said apart from them.
  testWidgets('a screen reader hears each raffle number digit by digit, with its draw, and never as money', (t) async {
    final semantics = t.ensureSemantics();
    await pumpIn(t, TicketStub(ticket: physicalTicket()));
    for (final (draw, digits) in [
      ('Daily', '0 0 0 1 8 4'),
      ('Weekly', '0 0 1 2 9 7'),
      ('Monthly', '0 0 0 0 5 3'),
      ('Quarterly', '0 0 1 5 2 7'),
    ]) {
      final label = find.bySemanticsLabel(RegExp('^$draw raffle, .+, number $digits'));
      expect(label, findsOneWidget, reason: draw);
      final spoken = t.getSemantics(label).label;
      expect(spoken, isNot(contains('KES')), reason: '$draw: a raffle number is not money');
      expect(spoken, isNot(contains('119S')), reason: '$draw: the Unique Ticket Number is said apart');
    }
    expect(find.bySemanticsLabel(RegExp('^Unique ticket number')), findsOneWidget);
    semantics.dispose();
  });
}
