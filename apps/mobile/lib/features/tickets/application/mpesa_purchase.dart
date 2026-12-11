import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/platform/haptics.dart';
import '../../../core/platform/preferences.dart';
import '../../wallet/application/money_flows.dart';
import '../../wallet/domain/wallet_models.dart';
import '../domain/ticket_models.dart';
import 'purchase_controller.dart';
import 'tickets_providers.dart';

/// Tickets bought with M-Pesa in one step (ADR 0057): the submitted value is how many. The server sends a prompt for
/// what the wallet is short and, once M-Pesa confirms the payment, buys the tickets in the same transaction; the
/// top-up's ticket order then holds them. Like a top-up, the flow lives for the session, so leaving the screen never
/// starts a second prompt. It is rebuilt on every session change (app.dart).
final mpesaPurchaseFlowProvider = Provider<MoneyFlow<TopUp>>((ref) {
  final repo = ref.watch(ticketsRepositoryProvider);
  return streamedTopUpFlow(
    ref,
    send: (quantity, key) => repo.buyWithMpesa(quantity: quantity, idempotencyKey: key),
    onSettled: (t) {
      if (t.ticketOrder?.status == TicketOrderStatus.bought) ref.read(hapticsProvider).play(HapticEvent.confirmed);
      ref.read(purchaseConfirmedProvider)(); // the wallet, the tickets, today's limit, the jackpots and the draws
    },
  );
});

/// What a player is asked to pay by M-Pesa for [quantity] tickets at [priceKes] each with [balanceKes] in the wallet:
/// what the wallet is short, at least the smallest top-up. The server works it out again and decides.
int mpesaAmount({required int priceKes, required int quantity, required int balanceKes, required int minTopUpKes}) {
  final short = priceKes * quantity - balanceKes;
  return short > minTopUpKes ? short : minTopUpKes;
}
