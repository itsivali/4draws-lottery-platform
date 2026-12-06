import '../../account/domain/account_models.dart';
import '../../wallet/domain/wallet_models.dart';
import 'ticket_models.dart';

enum BuyBlockReason { suspended, closed, selfExcluded, timedOut, phoneNotProved, inDebt, dailyLimit, lowBalance }

class BuyBlock {
  const BuyBlock(this.reason, {this.until});

  final BuyBlockReason reason;

  /// When a time-out ends (null for anything else, and for a permanent self-exclusion).
  final DateTime? until;
}

/// Why the player cannot buy [quantity] tickets now, from the server's own state, or null when nothing stands in the
/// way. The server still decides: this only keeps the button honest and says why it is off. Reasons go from the most
/// fundamental to the most practical, so a self-excluded player is never told to top up.
BuyBlock? buyBlock({
  required Account account,
  required TicketConfig config,
  required WalletStatement wallet,
  int quantity = 1,
  DateTime? now,
}) {
  if (account.status == 'closed') return const BuyBlock(BuyBlockReason.closed);
  if (account.status != 'active') return const BuyBlock(BuyBlockReason.suspended);
  final r = account.restriction;
  if (r != null && (r.until == null || r.until!.isAfter(now ?? DateTime.now()))) {
    return r.selfExclusion
        ? BuyBlock(BuyBlockReason.selfExcluded, until: r.until)
        : BuyBlock(BuyBlockReason.timedOut, until: r.until);
  }
  if (!account.phoneVerified) return const BuyBlock(BuyBlockReason.phoneNotProved);
  if (wallet.debtKes > 0) return const BuyBlock(BuyBlockReason.inDebt);
  if (config.remainingToday < quantity) return const BuyBlock(BuyBlockReason.dailyLimit);
  if (wallet.balanceKes < config.priceKes * quantity) return const BuyBlock(BuyBlockReason.lowBalance);
  return null;
}
