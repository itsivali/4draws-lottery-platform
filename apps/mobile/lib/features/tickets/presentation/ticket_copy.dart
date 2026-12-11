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
    'frozen' || 'signed' => (StatusTone.pending, 'Entries closed · drawn at 9:00'),
    'conducted' => (StatusTone.pending, 'Drawn · not a winner'),
    'approved' || 'paid' => (StatusTone.neutral, 'Drawn · not a winner'),
    'voided' => (StatusTone.warning, 'Draw voided · re-run'),
    _ => (StatusTone.neutral, p.drawStatus),
  };
}
