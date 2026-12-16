import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:lottery_mobile/core/api/json.dart';
import 'package:lottery_mobile/features/account/domain/account_models.dart';
import 'package:lottery_mobile/features/draws/domain/draw_models.dart';
import 'package:lottery_mobile/features/tickets/domain/ticket_models.dart';
import 'package:lottery_mobile/features/wallet/domain/wallet_models.dart';

import '../support/fixtures.dart';

JsonObject j(String s) => JsonObject(jsonDecode(s) as Map<String, Object?>);

void main() {
  test('a purchase as POST /v1/tickets sends it: numbered tickets, each in four draws', () {
    final r = TicketPurchase.fromJson(JsonObject(purchaseJson(balance: 950)));
    expect(r.quantity, 1);
    expect(r.totalKes, 50);
    expect(r.balanceKes, 950);
    final t = r.tickets.single;
    expect(t.number, '4D7K-M2QX-9H3A');
    expect(t.purchaseDate, DateTime.utc(2026, 10, 26));
    expect(t.draws.map((d) => d.type), DrawType.values);
    expect(t.draws[1].periodStart, DateTime.utc(2026, 10, 26), reason: 'weeks run Monday to Sunday');
    expect(t.wonKes, 0);
    expect(r.replayed, isFalse);
  });

  test('a missing required field is refused, never guessed', () {
    final bad = purchaseJson()..remove('balance_kes');
    expect(() => TicketPurchase.fromJson(JsonObject(bad)), throwsFormatException);
    final wrongType = purchaseJson()..['balance_kes'] = '950';
    expect(() => TicketPurchase.fromJson(JsonObject(wrongType)), throwsFormatException);
    final noNumber = ticketJson()..remove('ticket_number');
    expect(() => Ticket.fromJson(JsonObject(noNumber)), throwsFormatException);
  });

  test('the price, the limits and the four jackpots', () {
    final c = TicketConfig.fromJson(JsonObject(ticketConfigJson(remaining: 7)));
    expect((c.priceKes, c.maxPerPurchase, c.maxPerDay, c.remainingToday), (50, 10, 50, 7));
    final js = [for (final j in jackpotsJson()) Jackpot.fromJson(JsonObject(j))];
    expect(js.map((j) => j.type), DrawType.values);
    expect(js.last.jackpotKes, 420000);
  });

  test('each jackpot says what one ticket adds to it, and an older server that does not is still read', () {
    final js = [for (final j in jackpotsJson()) Jackpot.fromJson(JsonObject(j))];
    expect(js.map((j) => j.perTicketKes), [5, 3, 2, 1]);
    final old = Jackpot.fromJson(JsonObject({...jackpotsJson().first}..remove('per_ticket_kes')));
    expect(old.perTicketKes, isNull);
  });

  test('a ticket says what it gave each jackpot; an older server that does not is still read', () {
    final t = Ticket.fromJson(JsonObject(ticketJson()));
    expect(t.jackpotContributions!.dailyKes, 5);
    expect(DrawType.values.map(t.jackpotContributions!.of), [5, 3, 2, 1]);
    expect(t.purchasedAt, DateTime.utc(2026, 10, 26, 7));
    final old = Ticket.fromJson(JsonObject(ticketJson()..remove('jackpot_contributions')));
    expect(old.jackpotContributions, isNull);
    expect(old.number, '4D7K-M2QX-9H3A');
  });

  test('a purchase holds four entries for every ticket: from the server, or counted from the tickets', () {
    final three = [
      for (final id in ['a', 'b', 'c']) ticketJson(id: id),
    ];
    final p = TicketPurchase.fromJson(JsonObject(purchaseJson(tickets: three)));
    expect([p.entryCounts.daily, p.entryCounts.weekly, p.entryCounts.monthly, p.entryCounts.quarterly], [3, 3, 3, 3]);
    expect(p.entryCounts.total, 12);
    final older = TicketPurchase.fromJson(JsonObject(purchaseJson(tickets: three)..remove('entries')));
    expect(older.entries, isNull);
    expect(older.entryCounts.total, 12);
    for (final n in [1, 2, 3, 5]) {
      final c = EntryCounts.of([for (var i = 0; i < n; i++) Ticket.fromJson(JsonObject(ticketJson()))]);
      expect([c.daily, c.weekly, c.monthly, c.quarterly, c.total], [n, n, n, n, 4 * n]);
    }
    final order = TicketOrder.fromJson(
      JsonObject({
        'quantity': 1,
        'status': 'bought',
        'tickets': [ticketJson()],
        'entries': entriesJson(1),
      }),
    );
    expect(order.entryCounts.total, 4);
    final waiting = TicketOrder.fromJson(JsonObject({'quantity': 2, 'status': 'waiting'}));
    expect(waiting.entryCounts.total, 0, reason: 'no ticket, no entry, until M-Pesa confirms');
  });

  test('a won draw counts toward what the ticket has won', () {
    final json = ticketJson();
    (json['draws']! as List<Map<String, Object?>>)[0] = {
      'draw_type': 'daily',
      'period_start': '2026-10-26',
      'period_end': '2026-10-26',
      'draw_status': 'approved',
      'won': true,
      'draw_id': 'd1',
      'entry_no': 4,
      'prize_rank': 1,
      'prize_kes': 7500,
    };
    final t = Ticket.fromJson(JsonObject(json));
    expect(t.draws.first.drawn, isTrue);
    expect(t.wonKes, 7500);
  });

  test('draws, including nulls before the freeze and results after', () {
    final open = Draw.fromJson(JsonObject(drawJson(status: 'open')));
    expect(open.type, DrawType.daily);
    expect(open.status, DrawStatus.open);
    expect(open.seedCommit, isNull);
    expect(open.beacon, isNull);
    expect(open.hasResults, isFalse);

    final done = Draw.fromJson(
      JsonObject(
        drawJson(
          status: 'approved',
          results: [
            {'rank': 1, 'amount_kes': 5000, 'entry_no': 17, 'ticket_number': 'QX7M-2D4K-9H3A'},
          ],
        ),
      ),
    );
    expect(done.hasResults, isTrue);
    expect(done.results.single.entryNo, 17);
    expect(done.results.single.ticketNumber, 'QX7M-2D4K-9H3A');
    expect(done.beacon!.round, 123456);
    expect(() => Draw.fromJson(JsonObject(drawJson(status: 'mystery'))), throwsArgumentError);
  });

  test('a physical draw: entry number at payment, results hidden until approved (ADR 0060)', () {
    final json = ticketJson();
    (json['draws']! as List<Map<String, Object?>>)[0] = {
      'draw_type': 'daily',
      'period_start': '2026-10-26',
      'period_end': '2026-10-26',
      'draw_status': 'conducted',
      'selection_method': 'physical',
      'won': false,
      'draw_id': 'd1',
      'entry_no': 12,
      'entry_ref': '000012',
    };
    final p = Ticket.fromJson(JsonObject(json)).draws.first;
    expect((p.physical, p.entryRef, p.drawn), (true, '000012', false));
    expect(
      Ticket.fromJson(JsonObject(ticketJson())).draws.first.selectionMethod,
      'drand',
      reason: 'older servers send none',
    );
  });

  test('my entries and prizes', () {
    final m = MyDrawEntries.fromJson(
      j('''{"draw_id":"d1","user_id":"u1",
      "entries":[{"entry_no":3,"ticket_id":"t1","ticket_number":"4D7K-M2QX-9H3A"}],
      "prizes":[{"rank":2,"amount_kes":1000,"entry_no":3,"ticket_number":"4D7K-M2QX-9H3A","user_id":"u1"}]}'''),
    );
    expect(m.entries.single.entryNo, 3);
    expect(m.entries.single.ticketNumber, '4D7K-M2QX-9H3A');
    expect(m.prizes.single.amountKes, 1000);
  });

  test('wallet statement', () {
    final w = WalletStatement.fromJson(JsonObject(walletJson(balance: 850, debt: 0)));
    expect(w.balanceKes, 850);
    expect(w.transactions.first.kind, 'ticket');
    expect(w.transactions.first.amountKes, -100);
    expect(w.nextBefore, isNull);
    expect(w.topUp, isNull, reason: 'no bounds when top-ups are unavailable');
    final b = WalletStatement.fromJson(
      JsonObject({
        ...walletJson(),
        'top_up': {'min_kes': 1, 'max_kes': 250000},
      }),
    ).topUp!;
    expect((b.minKes, b.maxKes), (1, 250000));
  });

  test('top-up quick picks start at the server minimum', () {
    expect(const TopUpBounds(minKes: 1, maxKes: 250000).quickPicks, [1, 100, 200, 500, 1000]);
    expect(TopUpBounds.fallback.quickPicks, [10, 100, 200, 500, 1000]);
    expect(const TopUpBounds(minKes: 300, maxKes: 250000).quickPicks, [500, 1000]);
  });

  test('withdrawal bounds come from the wallet too, and are null while withdrawals are unavailable', () {
    final w = WalletStatement.fromJson(JsonObject({...walletJson(), 'withdraw': null}));
    expect(w.withdraw, isNull);
    final b = WalletStatement.fromJson(
      JsonObject({
        ...walletJson(),
        'withdraw': {'min_kes': 20, 'max_kes': 70000},
      }),
    ).withdraw!;
    expect((b.minKes, b.maxKes), (20, 70000));
    expect(b.quickPicks, [20, 100, 500, 1000]);
    expect(WithdrawBounds.fallback.quickPicks, [50, 100, 500, 1000]);
  });

  test('top-ups and payouts', () {
    final t = TopUp.fromJson(JsonObject(topUpJson(status: 'pending')));
    expect(t.status, TopUpStatus.pending);
    expect(t.status.settled, isFalse);
    expect(t.amountConfirmedKes, isNull);
    final u = TopUp.fromJson(JsonObject(topUpJson(status: 'unconfirmed')));
    expect(u.status, TopUpStatus.unconfirmed);
    expect(u.status.settled, isTrue, reason: 'the server has given up: nothing more comes from polling');
    expect(u.amountConfirmedKes, isNull);
    expect(u.claim, isNull);
    expect(u.canClaimReceipt, isTrue);
    final claimed = TopUp.fromJson(
      JsonObject(topUpJson(status: 'unconfirmed', claim: {'receipt': 'QJ7XK2M9PL', 'status': 'checking'})),
    );
    expect(claimed.claim!.receipt, 'QJ7XK2M9PL');
    expect(claimed.claim!.status, ReceiptClaimStatus.checking);
    expect(claimed.canClaimReceipt, isFalse, reason: 'one receipt at a time');
    final unverified = TopUp.fromJson(
      JsonObject(
        topUpJson(status: 'unconfirmed', claim: {'receipt': 'QJ7XK2M9PL', 'status': 'unverified', 'note': 'x'}),
      ),
    );
    expect(unverified.claim!.note, 'x');
    expect(unverified.canClaimReceipt, isTrue, reason: 'a refused receipt may be corrected');
    final c = TopUp.fromJson(JsonObject(topUpJson(status: 'credited', confirmed: 500)));
    expect(c.status.settled, isTrue);
    expect(c.amountConfirmedKes, 500);

    final p = Payout.fromJson(
      j('''{"id":"p1","kind":"prize","status":"paid","amount_kes":5000,"tax_kes":1000,
      "debt_repaid_kes":0,"net_kes":4000,"receipt":"SGH12345","created_at":"2026-10-26T10:00:00+03:00"}'''),
    );
    expect(p.status, PayoutStatus.paid);
    expect(p.netKes, 4000);
  });

  test('account with a restriction and kyc in review', () {
    final a = Account.fromJson(
      JsonObject(accountJson(kyc: 'manual_review', restriction: {'kind': 'self_exclusion', 'until': null})),
    );
    expect(a.kycStatus, KycStatus.manualReview);
    expect(a.restriction!.selfExclusion, isTrue);
    expect(a.restriction!.until, isNull);
    expect(a.closureRequestedAt, isNull);
  });

  test('deposit limits with a pending increase', () {
    final l = limitsFromJson(
      j(
        '''{"limits":{"daily":{"current":{"amount_kes":500,"effective_from":"2026-10-25T00:00:00Z"},
      "pending":{"amount_kes":1000,"effective_from":"2026-10-27T00:00:00Z"}},"weekly":{"current":null,"pending":null}}}''',
      ),
    );
    expect(l.deposit['daily']!.current!.amountKes, 500);
    expect(l.deposit['daily']!.pending!.amountKes, 1000);
    expect(l.deposit['weekly']!.current, isNull);
    expect(l.spend, isEmpty, reason: 'a server from before spending limits sends none');
  });

  test('spending limits on tickets come beside the deposit limits', () {
    final l = limitsFromJson(
      j('''{"limits":{},"spend_limits":{"weekly":{"current":{"amount_kes":700,"effective_from":"2026-10-25T00:00:00Z"},
      "pending":null}}}'''),
    );
    expect(l.deposit, isEmpty);
    expect(l.spend['weekly']!.current!.amountKes, 700);
  });

  test('loss limits come beside the others; older servers send none', () {
    final l = limitsFromJson(
      j(
        '{"limits":{},"loss_limits":{"monthly":{"current":null,"pending":{"amount_kes":900,'
        '"effective_from":"2026-10-25T00:00:00Z"}}}}',
      ),
    );
    expect(l.of(LimitKind.loss)['monthly']!.pending!.amountKes, 900);
    expect(l.of(LimitKind.spend), isEmpty);
    expect(limitsFromJson(j('{"limits":{}}')).loss, isEmpty);
  });

  test('a reality check with and without the session figures', () {
    final r = RealityCheck.fromJson(
      j('{"interval_minutes":30,"choices":[15,30,60,120],"since":"2026-10-25T09:00:00Z","spent_kes":150,"won_kes":0}'),
    );
    // a record compares a list by identity, so the list is checked with its own matcher
    expect((r.intervalMinutes, r.off, r.spentKes, r.wonKes), (30, false, 150, 0));
    expect(r.choices, [15, 30, 60, 120]);
    final bare = RealityCheck.fromJson(j('{"interval_minutes":0}'));
    expect((bare.off, bare.spentKes, bare.wonKes), (true, null, null));
    expect(bare.choices, [15, 30, 60, 120, 0], reason: 'an older server that sends no choices');
  });

  test('a top-up carries why it did not credit; older servers send no reason', () {
    final base = '"id":"p1","amount_requested_kes":50,"amount_confirmed_kes":null,"created_at":"2026-12-07T09:58:24Z"';
    expect(TopUp.fromJson(j('{$base,"status":"failed","reason":"mpesa_busy"}')).reason, 'mpesa_busy');
    expect(TopUp.fromJson(j('{$base,"status":"failed"}')).reason, isNull);
  });
}
