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
  return p.physical ? 'from ${formatDay(d)}, live by a presenter' : '${formatDay(d)}, 9:00';
}

/// A participation's draw-entry number, for a tile: "Entry 001247".
String? entryLabel(Participation p) => p.entryRef == null ? null : 'Entry ${p.entryRef}';

/// In place of a draw-entry number not given yet: a digital draw numbers its entries when they close; none is
/// invented before then.
const entryPending = 'Entry no. pending';

/// Whether a draw-entry number is still to come: the draw has not closed its entries. (A closed draw without one, from
/// before draw-entry numbers, shows none rather than "pending".)
bool entryAwaited(Participation p) => p.entryRef == null && const {'scheduled', 'open'}.contains(p.drawStatus);

/// Where a ticket stands in one draw, as an icon, a tone and a few words for a tile.
(StatusTone, IconData, String) participationTile(Participation p) {
  if (p.won) return (StatusTone.success, Icons.emoji_events_rounded, 'Won ${formatKes(p.prizeKes ?? 0)}');
  return switch (p.drawStatus) {
    'scheduled' || 'open' => (StatusTone.pending, Icons.hourglass_top_rounded, 'In the draw'),
    'frozen' when p.physical => (StatusTone.pending, Icons.lock_clock_rounded, 'Entries closed · slips printed'),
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
    'frozen' || 'signed' when p.physical => (StatusTone.pending, 'Entries closed · drawn live by a presenter'),
    'frozen' || 'signed' => (StatusTone.pending, 'Entries closed · drawn at 9:00'),
    'conducted' when p.physical => (StatusTone.pending, 'Drawn · results being approved'),
    'conducted' => (StatusTone.pending, 'Drawn · not a winner'),
    'approved' || 'paid' => (StatusTone.neutral, 'Drawn · not a winner'),
    'voided' => (StatusTone.warning, 'Draw voided · re-run'),
    _ => (StatusTone.neutral, p.drawStatus),
  };
}
