import 'package:flutter/material.dart';

import '../../../core/formatting/dates.dart';
import '../../../core/formatting/money.dart';
import '../../../core/widgets/status_pill.dart';
import '../../draws/domain/draw_models.dart';
import '../domain/purchase_eligibility.dart';
import '../domain/ticket_models.dart';

/// Why the buy button is off, in plain words, and the one action that helps (null when nothing in the app does).
({String title, String body, String? action, String? route}) describeBuyBlock(
  BuyBlock b, {
  required TicketConfig config,
  required int quantity,
}) => switch (b.reason) {
  BuyBlockReason.suspended => (
    title: 'Your account is suspended',
    body: 'Buying tickets is not available. Please contact support.',
    action: null,
    route: null,
  ),
  BuyBlockReason.closed => (
    title: 'This account is closed',
    body: 'Buying tickets is not available.',
    action: null,
    route: null,
  ),
  BuyBlockReason.selfExcluded => (
    title: "You're self-excluded",
    body: b.until == null
        ? 'You chose a permanent self-exclusion. Buying tickets is closed.'
        : 'Buying tickets is closed until ${formatEat(b.until!)}.',
    action: null,
    route: null,
  ),
  BuyBlockReason.timedOut => (
    title: "You're taking a break",
    body: b.until == null
        ? 'Buying tickets is paused for now.'
        : 'You can buy tickets again at ${formatEat(b.until!)}.',
    action: null,
    route: null,
  ),
  BuyBlockReason.phoneNotProved => (
    title: 'Confirm your number with a first top-up',
    body: 'Approving the M-Pesa prompt of your first top-up proves the number is yours.',
    action: 'Top up',
    route: '/wallet/top-up',
  ),
  BuyBlockReason.inDebt => (
    title: 'Buying is paused',
    body: 'A top-up was reversed by M-Pesa and money is owed. Your next top-up repays it first.',
    action: 'Open wallet',
    route: '/wallet',
  ),
  BuyBlockReason.dailyLimit => (
    title: config.remainingToday == 0
        ? "You've bought today's ${config.maxPerDay} tickets"
        : 'You can buy ${config.remainingToday} more today',
    body: 'The daily limit resets at midnight Nairobi time.',
    action: config.remainingToday == 0 ? 'See draws' : null,
    route: config.remainingToday == 0 ? '/draws' : null,
  ),
  BuyBlockReason.lowBalance => (
    title: 'Your balance is below the price',
    body:
        '${quantity == 1 ? 'A ticket costs' : '$quantity tickets cost'} ${formatKes(config.priceKes * quantity)}. Top up with M-Pesa first.',
    action: 'Top up',
    route: '/wallet/top-up',
  ),
};

/// Why tickets paid for with M-Pesa were not bought, in plain words (the money stayed in the wallet).
String ticketOrderReasonText(String? reason) => switch (reason) {
  'daily_limit' => "Today's ticket limit was reached before M-Pesa confirmed the payment.",
  'spend_limit' => 'The tickets would have gone over your spending limit.',
  'loss_limit' => 'The tickets could have taken you over your loss limit.',
  'session_limit' => "You had reached today's play-time limit, so no ticket was bought.",
  'restricted' => "You're taking a break, so no ticket was bought.",
  'in_debt' => 'Money was owed from a reversed top-up, and the payment repaid it first.',
  'low_balance' => 'The payment did not cover the price of the tickets.',
  'draw_closing' => 'A draw was closing at that moment.',
  'not_on_sale' => 'Tickets were not on sale at that moment.',
  'account' => 'Your account could not buy tickets at that moment.',
  'too_late' => 'M-Pesa confirmed the payment too long after you asked, so the ticket was not bought for you.',
  'not_paid' => 'The payment did not go through.',
  _ => 'The ticket could not be bought at that moment.',
};

const _monthNames = [
  'January',
  'February',
  'March',
  'April',
  'May',
  'June',
  'July',
  'August',
  'September',
  'October',
  'November',
  'December',
];
const _mon = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/// A draw's period, short: "Thu 11 Dec", "7 – 13 Dec", "December", "Oct – Dec 2026" (Q4).
String drawPeriodShort(Participation p) => switch (p.type) {
  DrawType.daily => formatDay(p.periodStart),
  DrawType.weekly =>
    p.periodStart.month == p.periodEnd.month
        ? '${p.periodStart.day} – ${p.periodEnd.day} ${_mon[p.periodEnd.month - 1]}'
        : '${p.periodStart.day} ${_mon[p.periodStart.month - 1]} – ${p.periodEnd.day} ${_mon[p.periodEnd.month - 1]}',
  DrawType.monthly => _monthNames[p.periodStart.month - 1],
  DrawType.quarterly =>
    'Q${(p.periodStart.month - 1) ~/ 3 + 1} · ${_mon[p.periodStart.month - 1]} – ${_mon[p.periodEnd.month - 1]}',
};

/// When a draw happens: entries close at midnight after its last day. A digital draw is drawn at 9:00 that morning
/// (Nairobi); a physical draw at its ceremony, announced by 4draws.
String drawDayText(Participation p) {
  final d = p.periodEnd.add(const Duration(days: 1));
  if (p.physical && p.fellBack) return 'digitally, as the live draw could not go ahead';
  return p.physical ? 'from ${formatDay(d)}, live by a presenter' : '${formatDay(d)}, 9:00';
}

/// A draw's raffle-number label on a ticket: "DAILY RAFFLE".
String raffleLabel(DrawType t) => '${drawTypeShort(t).toUpperCase()} RAFFLE';

/// Under a raffle number: what the number is for in that draw.
String raffleNumberNote(Participation p) => p.physical && p.fellBack
    ? 'Drawn digitally instead: the live draw could not go ahead'
    : p.physical
    ? 'Printed on a slip and called in the live draw'
    : 'Your entry number in the digital draw';

/// In place of a raffle number not given yet: a digital draw numbers its entries when they close; none is invented
/// before then.
const entryPending = 'Entry number pending';

/// Why a raffle number is still pending.
const entryPendingNote = 'Number assigned when entries close';

/// Whether a draw-entry number is still to come: the draw has not closed its entries. (A closed draw without one, from
/// before draw-entry numbers, shows none rather than "pending".)
bool entryAwaited(Participation p) => p.entryRef == null && const {'scheduled', 'open'}.contains(p.drawStatus);

/// A ticket's four participations in draw order (daily, weekly, monthly, quarterly), whatever order the server sent.
List<Participation> drawsInOrder(Ticket t) => [...t.draws]..sort((a, b) => a.type.index.compareTo(b.type.index));

/// A raffle number read out digit by digit, with its draw and period: "Daily raffle, Fri 18 Dec, number 0 0 0 1 8 4".
String raffleSemantics(Participation p) => p.entryRef == null
    ? '${drawTypeShort(p.type)} raffle, ${drawPeriodShort(p)}, number pending. $entryPendingNote'
    : '${drawTypeShort(p.type)} raffle, ${drawPeriodShort(p)}, number ${p.entryRef!.split('').join(' ')}';

/// The ticket's state as a whole, from its draws' states on the server: refunded, won, in play, results pending (a
/// draw is drawn but its result not yet approved) or completed.
(StatusTone, IconData, String) ticketState(Ticket t) {
  if (t.refunded) return (StatusTone.neutral, Icons.undo_rounded, 'Refunded');
  if (t.wonKes > 0) return (StatusTone.success, Icons.emoji_events_rounded, 'Won ${formatKes(t.wonKes)}');
  final s = t.draws.map((p) => p.drawStatus).toSet();
  if (s.any(const {'scheduled', 'open', 'frozen', 'signed', 'voided'}.contains)) {
    return (StatusTone.pending, Icons.hourglass_top_rounded, 'In play');
  }
  if (s.contains('conducted')) return (StatusTone.pending, Icons.fact_check_outlined, 'Results pending');
  return (StatusTone.neutral, Icons.check_rounded, 'Completed');
}

/// Where a ticket stands in one draw, as an icon, a tone and a few words for a tile.
(StatusTone, IconData, String) participationTile(Participation p) {
  if (p.won) return (StatusTone.success, Icons.emoji_events_rounded, 'Won ${formatKes(p.prizeKes ?? 0)}');
  return switch (p.drawStatus) {
    'scheduled' || 'open' => (StatusTone.pending, Icons.hourglass_top_rounded, 'In the draw'),
    'frozen' when p.physical => (StatusTone.pending, Icons.lock_clock_rounded, 'Entries closed · slips printed'),
    'signed' when p.physical && p.fellBack => (StatusTone.pending, Icons.memory_rounded, 'To be drawn digitally'),
    'signed' when p.physical => (StatusTone.pending, Icons.lock_clock_rounded, 'Ready to draw'),
    'frozen' || 'signed' => (StatusTone.pending, Icons.lock_clock_rounded, 'Entries closed'),
    'conducted' when p.physical => (StatusTone.pending, Icons.fact_check_outlined, 'Drawn · results being approved'),
    'conducted' => (StatusTone.pending, Icons.casino_outlined, 'Drawn · results soon'),
    'approved' || 'paid' => (StatusTone.neutral, Icons.check_rounded, 'Not a winner'),
    'voided' => (StatusTone.warning, Icons.replay_rounded, 'Re-run'),
    _ => (StatusTone.neutral, Icons.circle_outlined, p.drawStatus),
  };
}

/// Whether a ticket can still win: one of its draws has not been drawn yet.
bool stillInPlay(Ticket t) =>
    !t.refunded &&
    t.draws.any((p) => const {'scheduled', 'open', 'frozen', 'signed', 'conducted', 'voided'}.contains(p.drawStatus));

String drawTypeShort(DrawType t) => switch (t) {
  DrawType.daily => 'Daily',
  DrawType.weekly => 'Weekly',
  DrawType.monthly => 'Monthly',
  DrawType.quarterly => 'Quarterly',
};

/// Where a ticket stands in one of its draws, in words.
(StatusTone, String) participationStatus(Participation p) {
  if (p.won) return (StatusTone.success, 'Won prize ${p.prizeRank} · ${formatKes(p.prizeKes ?? 0)}');
  return switch (p.drawStatus) {
    'scheduled' || 'open' => (StatusTone.neutral, 'In the draw'),
    'signed' when p.physical && p.fellBack => (StatusTone.pending, 'Entries closed · drawn digitally instead of live'),
    'frozen' || 'signed' when p.physical => (StatusTone.pending, 'Entries closed · drawn live by a presenter'),
    'frozen' || 'signed' => (StatusTone.pending, 'Entries closed · drawn at 9:00'),
    'conducted' when p.physical => (StatusTone.pending, 'Drawn · results being approved'),
    'conducted' => (StatusTone.pending, 'Drawn · not a winner'),
    'approved' || 'paid' => (StatusTone.neutral, 'Drawn · not a winner'),
    'voided' => (StatusTone.warning, 'Draw voided · re-run'),
    _ => (StatusTone.neutral, p.drawStatus),
  };
}

/// The Tickets page's introduction: what one ticket is.
const fourDrawsTitle = 'One ticket. Four draws. Four raffle numbers.';
const fourDrawsBody =
    'Every ticket gives you one entry into each of the four draws. Each draw has its own raffle number.';

/// Whether any of these (not refunded) tickets is an entry in the draw of this type and period.
bool holdsEntry(Iterable<Ticket> tickets, DrawType type, DateTime periodStart) => tickets.any(
  (t) =>
      !t.refunded &&
      t.draws.any(
        (p) =>
            p.type == type &&
            p.periodStart.year == periodStart.year &&
            p.periodStart.month == periodStart.month &&
            p.periodStart.day == periodStart.day,
      ),
);

/// What the ticket's four raffle numbers are, said only as far as the server's data supports it (ADR 0062): four
/// different numbers given at purchase; four different numbers; some still to come from a digital draw; or numbers
/// each draw gave separately, which may repeat (tickets from before every draw was live).
(IconData, String) numberingNote(Ticket t) {
  final pending = t.draws.where((p) => p.entryRef == null && entryAwaited(p)).length;
  if (t.numberedAtPurchase && t.fourDifferent) {
    return (Icons.verified_outlined, 'Four different raffle numbers, all given when you bought the ticket.');
  }
  if (t.fourDifferent) return (Icons.verified_outlined, 'Four different raffle numbers, one in each draw.');
  if (pending > 0) {
    final given = t.draws.length - pending;
    return (
      Icons.schedule_rounded,
      '$given of ${t.draws.length} raffle numbers given. A digital draw gives its number when its entries close.',
    );
  }
  return (
    Icons.info_outline_rounded,
    'Each draw gave this ticket its own number, so two of them can be the same. A number is only ever called in its '
        'own draw.',
  );
}

/// The steps a draw goes through, for a ticket's lifecycle: (label, done, current).
List<(String, bool, bool)> drawSteps(Participation p) {
  const order = ['open', 'frozen', 'signed', 'conducted', 'approved'];
  var at = switch (p.drawStatus) {
    'scheduled' || 'open' => 0,
    'frozen' => 1,
    'signed' => 2,
    'conducted' => 3,
    'approved' || 'paid' => 4,
    _ => 0, // voided: the re-run starts again
  };
  if (p.won && at < 4) at = 4;
  final labels = [
    'Entries open',
    'Entries closed',
    p.physical && !p.fellBack ? 'Slips checked · authorised' : 'Signed by two officials',
    p.physical && !p.fellBack ? 'Drawn live' : 'Drawn',
    'Results published',
  ];
  // published is the last step: once there, every step is done and none is still to come
  final last = order.length - 1;
  return [for (final (i, _) in order.indexed) (labels[i], i < at || at == last, i == at && at != last)];
}
