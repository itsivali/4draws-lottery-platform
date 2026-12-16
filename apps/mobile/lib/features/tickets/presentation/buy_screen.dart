import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../app/theme/tokens.dart';
import '../../../core/formatting/dates.dart';
import '../../../core/formatting/money.dart';
import '../../../core/formatting/phone.dart';
import '../../../core/widgets/announce.dart';
import '../../../core/widgets/app_card.dart';
import '../../../core/widgets/async_view.dart';
import '../../../core/widgets/busy_button.dart';
import '../../../core/widgets/confirm_sheet.dart';
import '../../../core/widgets/content_frame.dart';
import '../../../core/widgets/failure_text.dart';
import '../../../core/widgets/hero_card.dart';
import '../../../core/widgets/inline_banner.dart';
import '../../../core/widgets/skeleton.dart';
import '../../../core/widgets/status_pill.dart';
import '../../account/application/account_providers.dart';
import '../../account/domain/account_models.dart';
import '../../wallet/application/money_flows.dart';
import '../../wallet/application/settlement_flow.dart';
import '../../wallet/application/wallet_providers.dart';
import '../../wallet/domain/wallet_models.dart';
import '../../wallet/presentation/money_flow_view.dart';
import '../../wallet/presentation/receipt_claim_card.dart';
import '../../wallet/presentation/wallet_copy.dart';
import '../application/mpesa_purchase.dart';
import '../application/purchase_controller.dart';
import '../application/tickets_providers.dart';
import '../domain/purchase_eligibility.dart';
import '../domain/ticket_models.dart';
import 'jackpot_growth.dart';
import 'purchase_status_panel.dart';
import 'ticket_copy.dart';
import 'widgets/purchased_tickets.dart';
import 'widgets/ticket_stub.dart';

/// Buying numbered tickets (ADR 0043): the four jackpots, the price, how many, and the tickets once issued.
class BuyTicketsScreen extends ConsumerStatefulWidget {
  const BuyTicketsScreen({super.key});

  @override
  ConsumerState<BuyTicketsScreen> createState() => _BuyTicketsScreenState();
}

class _BuyTicketsScreenState extends ConsumerState<BuyTicketsScreen> {
  int _quantity = 1;

  Future<void> _buy(TicketConfig config, int balance) async {
    final total = config.priceKes * _quantity;
    final ok = await confirmAction(
      context,
      title: _quantity == 1
          ? 'Buy a ticket for ${formatKes(total)}?'
          : 'Buy $_quantity tickets for ${formatKes(total)}?',
      facts: [
        ('Price', '${formatKes(config.priceKes)} a ticket'),
        ('Paid from', 'Your wallet (${formatKes(balance)})'),
        ('Each ticket enters', "Today's, this week's, this month's and this quarter's draw"),
        ('Left today after this', '${config.remainingToday - _quantity} of ${config.maxPerDay}'),
      ],
      note: 'Ticket numbers are drawn at random by our server. Prizes come only from the draws.',
      confirmLabel: 'Buy for ${formatKes(total)}',
    );
    if (ok && mounted) await ref.read(purchaseControllerProvider.notifier).buy(_quantity);
  }

  /// Buys in one step when the wallet is short (ADR 0057): M-Pesa pays what is missing and the server buys the
  /// tickets once the payment is confirmed.
  Future<void> _buyWithMpesa(TicketConfig config, WalletStatement wallet, Account account, MoneyFlow<TopUp> m) async {
    final total = config.priceKes * _quantity;
    final pay = mpesaAmount(
      priceKes: config.priceKes,
      quantity: _quantity,
      balanceKes: wallet.balanceKes,
      minTopUpKes: wallet.topUp!.minKes,
    );
    final fromWallet = total - pay;
    final left = wallet.balanceKes + pay - total;
    final ok = await confirmAction(
      context,
      title: _quantity == 1
          ? 'Buy a ticket for ${formatKes(total)}?'
          : 'Buy $_quantity tickets for ${formatKes(total)}?',
      facts: [
        ('Price', '${formatKes(config.priceKes)} a ticket'),
        ('Paid by M-Pesa', formatKes(pay)),
        if (fromWallet > 0) ('From your wallet', formatKes(fromWallet)),
        ('M-Pesa prompt goes to', formatMsisdn(account.msisdn)),
        ('Each ticket enters', "Today's, this week's, this month's and this quarter's draw"),
      ],
      note:
          'Approve the prompt on your phone with your M-Pesa PIN. As soon as M-Pesa confirms the payment, your '
          '${_quantity == 1 ? 'ticket is' : 'tickets are'} bought and the ${_quantity == 1 ? 'number shows' : 'numbers show'} here. '
          '${left > 0 ? '${formatKes(left)} stays in your wallet. ' : ''}'
          'If the ${_quantity == 1 ? 'ticket' : 'tickets'} cannot be bought at that moment, the money stays in your wallet.',
      confirmLabel: 'Send M-Pesa prompt',
    );
    if (ok && mounted) m.submit(_quantity);
  }

  void _announce(PurchaseFlow? prev, PurchaseFlow next) {
    if (prev?.stage == next.stage) return;
    switch (next.stage) {
      case PurchaseStage.confirmed:
        final r = next.result!;
        announce(
          context,
          '${r.quantity == 1 ? 'Ticket' : '${r.quantity} tickets'} bought: ${r.tickets.map((t) => t.number).join(', ')}',
        );
      case PurchaseStage.refused:
        announce(context, describeFailure(next.failure!).title);
      case PurchaseStage.uncertain:
        announce(context, 'Checking whether your purchase went through.');
      case PurchaseStage.idle || PurchaseStage.submitting:
        break;
    }
  }

  @override
  Widget build(BuildContext context) {
    ref.listen(purchaseControllerProvider, _announce);
    final flow = ref.watch(purchaseControllerProvider);
    final ctl = ref.read(purchaseControllerProvider.notifier);
    final config = ref.watch(ticketConfigProvider);
    final account = ref.watch(accountProvider);
    final wallet = ref.watch(walletStatementProvider);
    final jackpots = ref.watch(jackpotsProvider);
    final mine = ref.watch(myTicketsProvider);
    final mpesa = ref.watch(mpesaPurchaseFlowProvider);
    final t = Theme.of(context).textTheme;

    Widget buyCard() {
      final error = config.error ?? account.error ?? wallet.error;
      if (error != null && !(config.hasValue && account.hasValue && wallet.hasValue)) {
        return ErrorNotice(
          error: error,
          what: 'ticket sales',
          onRetry: () => ref
            ..invalidate(ticketConfigProvider)
            ..invalidate(accountProvider)
            ..invalidate(walletStatementProvider),
        );
      }
      if (!(config.hasValue && account.hasValue && wallet.hasValue)) {
        return const Skeleton(height: 220, radius: Radii.card);
      }
      final cfg = config.requireValue, a = account.requireValue, w = wallet.requireValue;
      final most = cfg.maxPerPurchase < cfg.remainingToday ? cfg.maxPerPurchase : cfg.remainingToday;
      final quantity = _quantity.clamp(1, most < 1 ? 1 : most);
      final block = buyBlock(account: a, config: cfg, wallet: w, quantity: quantity);
      // short of the price (or the number not yet proved, which the approved prompt proves): pay by M-Pesa in one step
      final viaMpesa =
          w.topUp != null &&
          (block?.reason == BuyBlockReason.lowBalance ||
              (block?.reason == BuyBlockReason.phoneNotProved && w.balanceKes < cfg.priceKes * quantity));
      // one at a time: a prompt in flight, or its outcome on screen until the player is done with it
      final mpesaStage = mpesa.flow.state.value.stage;
      final mpesaBusy = mpesaStage != SettlementStage.ready && mpesaStage != SettlementStage.refused;
      final busy = flow.busy || mpesaBusy;
      final pay = viaMpesa
          ? mpesaAmount(
              priceKes: cfg.priceKes,
              quantity: quantity,
              balanceKes: w.balanceKes,
              minTopUpKes: w.topUp!.minKes,
            )
          : 0;
      return AppCard(
        title: 'Buy tickets',
        icon: Icons.confirmation_number_outlined,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text('${formatKes(cfg.priceKes)} a ticket', style: t.headlineSmall),
            const SizedBox(height: Space.xs),
            Text(
              '${cfg.remainingToday} of ${cfg.maxPerDay} left today · balance ${formatKes(w.balanceKes)}',
              style: t.bodySmall,
            ),
            const SizedBox(height: Space.lg),
            Row(
              children: [
                Expanded(child: Text('How many', style: t.bodyLarge)),
                IconButton.outlined(
                  tooltip: 'One fewer',
                  onPressed: quantity > 1 && !busy
                      ? () => setState(() => _quantity = (_quantity.clamp(1, most) - 1).clamp(1, most))
                      : null,
                  icon: const Icon(Icons.remove_rounded),
                ),
                // its own node, so a screen reader hears the new count and not the whole card
                Semantics(
                  container: true,
                  liveRegion: true,
                  label: '$quantity ${quantity == 1 ? 'ticket' : 'tickets'}',
                  excludeSemantics: true,
                  child: SizedBox(
                    width: 48,
                    child: Text('$quantity', textAlign: TextAlign.center, style: t.titleLarge),
                  ),
                ),
                IconButton.outlined(
                  tooltip: 'One more',
                  // from the current count, not the one this build saw: two quick taps add two
                  onPressed: quantity < most && !busy
                      ? () => setState(() => _quantity = (_quantity.clamp(1, most) + 1).clamp(1, most))
                      : null,
                  icon: const Icon(Icons.add_rounded),
                ),
              ],
            ),
            const SizedBox(height: Space.lg),
            if (viaMpesa && !busy) ...[
              Text(
                '${w.balanceKes > 0 ? 'Your wallet has ${formatKes(w.balanceKes)}. ' : ''}'
                'Pay ${formatKes(pay)} with M-Pesa from ${formatMsisdn(a.msisdn)} and your '
                '${quantity == 1 ? 'ticket is' : 'tickets are'} bought as soon as M-Pesa confirms it.',
                style: t.bodyMedium,
              ),
              const SizedBox(height: Space.lg),
            ] else if (block != null && !busy) ...[
              Builder(
                builder: (context) {
                  final d = describeBuyBlock(block, config: cfg, quantity: quantity);
                  return InlineBanner(
                    tone: StatusTone.warning,
                    icon: Icons.info_rounded,
                    title: d.title,
                    message: d.body,
                    actionLabel: d.action,
                    onAction: d.route == null ? null : () => context.go(d.route!),
                  );
                },
              ),
              const SizedBox(height: Space.lg),
            ],
            if (viaMpesa)
              BusyButton(
                label: 'Buy with M-Pesa · ${formatKes(pay)}',
                icon: Icons.phone_iphone_rounded,
                busy: mpesa.flow.state.value.stage == SettlementStage.sending,
                onPressed: busy
                    ? null
                    : () {
                        _quantity = quantity;
                        _buyWithMpesa(cfg, w, a, mpesa);
                      },
              )
            else
              BusyButton(
                label:
                    'Buy ${quantity == 1 ? 'a ticket' : '$quantity tickets'} · ${formatKes(cfg.priceKes * quantity)}',
                icon: Icons.confirmation_number_rounded,
                busy: flow.stage == PurchaseStage.submitting,
                onPressed: block != null || busy
                    ? null
                    : () {
                        _quantity = quantity;
                        _buy(cfg, w.balanceKes);
                      },
              ),
          ],
        ),
      );
    }

    return Scaffold(
      appBar: AppBar(
        title: Semantics(header: true, child: const Text('Tickets')),
        actions: [TextButton(onPressed: () => context.go('/tickets/mine'), child: const Text('My tickets'))],
      ),
      body: SafeArea(
        top: false,
        child: RefreshIndicator(
          onRefresh: () async {
            ref
              ..invalidate(jackpotsProvider)
              ..invalidate(ticketConfigProvider)
              ..invalidate(walletStatementProvider)
              ..invalidate(myTicketsProvider);
          },
          child: ListView(
            padding: const EdgeInsets.fromLTRB(Space.lg, Space.lg, Space.lg, Space.xxl),
            children: [
              ContentFrame(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    AsyncView(
                      value: jackpots,
                      what: 'the jackpots',
                      onRetry: () => ref.invalidate(jackpotsProvider),
                      data: (list) => _Jackpots(jackpots: list),
                    ),
                    const SizedBox(height: Space.lg),
                    PurchaseStatusPanel(
                      flow: flow,
                      onDone: ctl.dismiss,
                      onCheckAgain: ctl.checkAgain,
                      onForget: ctl.forget,
                      onSetAside: ctl.setAside,
                    ),
                    if (flow.stage != PurchaseStage.idle) const SizedBox(height: Space.lg),
                    ValueListenableBuilder<SettlementState<TopUp>>(
                      valueListenable: mpesa.flow.state,
                      builder: (context, s, _) => Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          if (s.stage != SettlementStage.ready) ...[
                            _MpesaPurchaseStatus(flow: mpesa.flow),
                            const SizedBox(height: Space.lg),
                          ],
                          buyCard(),
                        ],
                      ),
                    ),
                    const SizedBox(height: Space.lg),
                    AsyncView(
                      value: mine,
                      what: 'your tickets',
                      onRetry: () => ref.invalidate(myTicketsProvider),
                      data: (page) => page.tickets.isEmpty
                          ? const SizedBox.shrink()
                          : Column(
                              crossAxisAlignment: CrossAxisAlignment.stretch,
                              children: [
                                Semantics(header: true, child: Text('Your latest tickets', style: t.titleMedium)),
                                const SizedBox(height: Space.sm),
                                for (final ticket in page.tickets.take(3)) ...[
                                  TicketStub(
                                    ticket: ticket,
                                    compact: true,
                                    onTap: () => context.go('/tickets/${ticket.id}'),
                                  ),
                                  const SizedBox(height: Space.sm),
                                ],
                                TextButton(
                                  onPressed: () => context.go('/tickets/mine'),
                                  child: const Text('All my tickets'),
                                ),
                              ],
                            ),
                    ),
                    const SizedBox(height: Space.lg),
                    const _HowTicketsWork(),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// Where tickets bought with M-Pesa stand: the prompt, the payment, then the ticket numbers (or why the money stayed in
/// the wallet).
class _MpesaPurchaseStatus extends StatelessWidget {
  const _MpesaPurchaseStatus({required this.flow});

  final SettlementFlow<TopUp> flow;

  static String _tickets(int n) => n == 1 ? 'ticket' : '$n tickets';

  (StatusTone, String, String) _describe(TopUp x) {
    final paid = formatKes(x.amountConfirmedKes ?? x.amountRequestedKes);
    final o = x.ticketOrder;
    final n = o?.quantity ?? 1;
    return switch (x.status) {
      TopUpStatus.credited when o?.status == TicketOrderStatus.bought => (
        StatusTone.success,
        n == 1 ? 'Ticket bought' : '$n tickets bought',
        "Paid $paid with M-Pesa. ${n == 1 ? 'Your ticket is' : 'Each ticket is'} in today's, this week's, this "
            "month's and this quarter's draw.",
      ),
      TopUpStatus.credited => (
        StatusTone.warning,
        'Paid · ${_tickets(n)} not bought',
        '${ticketOrderReasonText(o?.reason)} The $paid you paid is in your wallet, so you can buy from it.',
      ),
      TopUpStatus.failed => (
        StatusTone.error,
        'Not completed',
        '${topUpReasonText(x.reason) ?? 'M-Pesa did not confirm a payment. Usually nothing was taken.'} No ticket was bought.',
      ),
      TopUpStatus.unconfirmed => (
        StatusTone.warning,
        'Not confirmed yet',
        'M-Pesa has not confirmed this payment to us, so no ticket was bought. If you got an M-Pesa message for it, '
            'the money was taken and we credit it to your wallet once we have checked the statement; please do not '
            'pay again. If no money left your M-Pesa, nothing was paid.',
      ),
      TopUpStatus.reversed => (StatusTone.warning, 'Reversed', 'M-Pesa took this payment back.'),
      TopUpStatus.pending => (StatusTone.pending, 'Waiting for M-Pesa', ''),
    };
  }

  @override
  Widget build(BuildContext context) => AppCard(
    child: SettlementStatusView<TopUp>(
      flow: flow,
      pendingText:
          'Approve the M-Pesa prompt on your phone. Your ticket is bought as soon as M-Pesa confirms the payment, '
          'usually within a minute.',
      pendingTextOf: (x) => topUpPendingText(x.stage),
      describe: _describe,
      below: (x) => switch (x) {
        TopUp(
          status: TopUpStatus.credited,
          ticketOrder: final TicketOrder order && TicketOrder(status: TicketOrderStatus.bought),
        ) =>
          Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              PurchasedTickets(
                tickets: order.tickets,
                entries: order.entryCounts,
                paidKes: order.tickets.fold(0, (a, t) => a + t.priceKes),
              ),
              const SizedBox(height: Space.sm),
              Align(
                alignment: Alignment.centerLeft,
                child: TextButton(onPressed: () => context.go('/tickets/mine'), child: const Text('All my tickets')),
              ),
            ],
          ),
        TopUp(status: TopUpStatus.unconfirmed || TopUpStatus.failed) => ReceiptClaimCard(
          topUp: x,
          compact: x.status == TopUpStatus.failed,
          onChanged: flow.refresh,
        ),
        _ => null,
      },
      doneLabel: 'Done',
      onDone: flow.reset,
    ),
  );
}

/// The four jackpots, each with when its current draw closes.
class _Jackpots extends StatelessWidget {
  const _Jackpots({required this.jackpots});

  final List<Jackpot> jackpots;

  @override
  Widget build(BuildContext context) {
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    return HeroCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text('Four jackpots, one ticket', style: t.titleMedium?.copyWith(color: c.onHero)),
          const SizedBox(height: Space.md),
          Wrap(
            spacing: Space.lg,
            runSpacing: Space.md,
            children: [
              for (final j in jackpots)
                SizedBox(
                  width: 140,
                  child: MergeSemantics(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(drawTypeShort(j.type), style: t.labelMedium?.copyWith(color: c.onHeroMuted)),
                        Text(
                          formatKes(j.jackpotKes),
                          style: t.titleLarge?.copyWith(color: c.onHero, fontWeight: FontWeight.w700),
                        ),
                        Text(
                          jackpotSubline(j, formatEat(j.closesAt)),
                          style: t.bodySmall?.copyWith(color: c.onHeroMuted),
                        ),
                      ],
                    ),
                  ),
                ),
            ],
          ),
          if (addsToAll(jackpots)) ...[
            const SizedBox(height: Space.md),
            Text(everyTicketAdds, style: t.bodySmall?.copyWith(color: c.onHeroMuted)),
          ],
        ],
      ),
    );
  }
}

class _HowTicketsWork extends StatelessWidget {
  const _HowTicketsWork();

  @override
  Widget build(BuildContext context) {
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    Widget point(IconData icon, String text, {bool strong = false}) => Padding(
      padding: const EdgeInsets.only(bottom: Space.md),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          ExcludeSemantics(child: Icon(icon, size: 20, color: c.primary)),
          const SizedBox(width: Space.md),
          Expanded(
            child: Text(text, style: strong ? t.bodyMedium?.copyWith(fontWeight: FontWeight.w600) : t.bodyMedium),
          ),
        ],
      ),
    );
    return AppCard(
      title: 'How tickets work',
      icon: Icons.help_outline_rounded,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          point(
            Icons.confirmation_number_outlined,
            'Each ticket has its own number, drawn at random by our server. It never changes.',
          ),
          point(
            Icons.event_repeat_rounded,
            "Each ticket is one entry in today's, this week's, this month's and this quarter's draw (Nairobi time). Winning one draw does not take it out of the others.",
          ),
          point(
            Icons.savings_outlined,
            'Part of every ticket grows the four jackpots. Each draw pays most of its jackpot to three winners.',
          ),
          point(
            Icons.verified_outlined,
            'Every ticket has a draw-entry number in each of its draws. Draws are run in front of two officials, and every result is approved by two before it is published.',
            strong: true,
          ),
          Align(
            alignment: Alignment.centerLeft,
            child: TextButton(onPressed: () => context.go('/account/how-it-works'), child: const Text('How it works')),
          ),
        ],
      ),
    );
  }
}
