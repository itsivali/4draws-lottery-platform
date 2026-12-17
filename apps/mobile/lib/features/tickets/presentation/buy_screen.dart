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
import '../../../core/widgets/inline_banner.dart';
import '../../../core/widgets/skeleton.dart';
import '../../../core/widgets/status_pill.dart';
import '../../account/application/account_providers.dart';
import '../../account/domain/account_models.dart';
import '../../draws/domain/draw_models.dart';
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
import 'purchase_status_panel.dart';
import 'ticket_copy.dart';
import 'widgets/purchased_tickets.dart';
import 'widgets/ticket_stub.dart';

/// The Tickets page (ADR 0043): what one ticket is (four draws, four raffle numbers), the player's latest tickets with
/// their numbers, buying (wallet or M-Pesa) and the tickets once issued. The jackpots' money is on the Draws page.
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
                    _FourDraws(jackpots: jackpots.value, tickets: mine.value?.tickets),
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
                          // the player's own tickets before anything else to read; while a purchase's result is on
                          // screen it shows the new tickets, so the list waits until it is dismissed
                          AsyncView(
                            value: mine,
                            what: 'your tickets',
                            onRetry: () => ref.invalidate(myTicketsProvider),
                            data: (page) =>
                                page.tickets.isEmpty ||
                                    flow.stage == PurchaseStage.confirmed ||
                                    s.stage != SettlementStage.ready
                                ? const SizedBox.shrink()
                                : Padding(
                                    padding: const EdgeInsets.only(bottom: Space.lg),
                                    child: _LatestTickets(page: page),
                                  ),
                          ),
                          buyCard(),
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
        'Paid $paid with M-Pesa. ${n == 1 ? 'Its four raffle numbers are below.' : 'Each ticket has its own four raffle numbers.'}',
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

/// One ticket, four draws, four raffle numbers: a compact, neutral card that names the four draws, when each closes,
/// and whether the player holds an entry in it. No money: the jackpots are on the Draws page.
class _FourDraws extends StatelessWidget {
  const _FourDraws({required this.jackpots, required this.tickets});

  /// The current draws (for when each closes); null while loading or on an error, when the card shows the names only.
  final List<Jackpot>? jackpots;

  /// The player's latest tickets (for whether they hold an entry); null while loading.
  final List<Ticket>? tickets;

  @override
  Widget build(BuildContext context) {
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    return Container(
      padding: const EdgeInsets.all(Space.lg),
      decoration: BoxDecoration(
        color: c.surface,
        borderRadius: BorderRadius.circular(Radii.card),
        border: Border.all(color: c.border),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Semantics(
            header: true,
            child: Text(fourDrawsTitle, style: t.titleMedium?.copyWith(fontWeight: FontWeight.w700)),
          ),
          const SizedBox(height: Space.xs),
          Text(fourDrawsBody, style: t.bodySmall?.copyWith(color: c.inkMuted)),
          const SizedBox(height: Space.md),
          LayoutBuilder(
            builder: (context, box) {
              final scale = MediaQuery.textScalerOf(context).scale(1);
              final across = box.maxWidth / scale >= 560 ? 4 : 2;
              final width = (box.maxWidth - Space.sm * (across - 1)) / across;
              return Wrap(
                spacing: Space.sm,
                runSpacing: Space.sm,
                children: [
                  for (final type in DrawType.values)
                    SizedBox(
                      width: width,
                      child: _DrawChip(
                        type: type,
                        jackpot: jackpots?.where((j) => j.type == type).firstOrNull,
                        tickets: tickets,
                      ),
                    ),
                ],
              );
            },
          ),
        ],
      ),
    );
  }
}

/// One draw on the four-draw card: its name, when its entries close, and whether the player is in it.
class _DrawChip extends StatelessWidget {
  const _DrawChip({required this.type, required this.jackpot, required this.tickets});

  final DrawType type;
  final Jackpot? jackpot;
  final List<Ticket>? tickets;

  @override
  Widget build(BuildContext context) {
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    final j = jackpot;
    final entered = j != null && tickets != null && holdsEntry(tickets!, type, j.periodStart);
    return MergeSemantics(
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: Space.sm, vertical: Space.sm),
        decoration: BoxDecoration(color: c.surfaceMuted, borderRadius: BorderRadius.circular(Radii.md)),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              drawTypeShort(type),
              style: t.labelLarge?.copyWith(fontWeight: FontWeight.w700, color: c.primary),
            ),
            if (j != null)
              Text('Closes ${formatEatDayTime(j.closesAt)}', style: t.bodySmall?.copyWith(color: c.inkMuted)),
            if (j != null && tickets != null)
              Row(
                children: [
                  Icon(
                    entered ? Icons.check_circle_rounded : Icons.radio_button_unchecked_rounded,
                    size: 14,
                    color: entered ? c.success : c.inkMuted,
                  ),
                  const SizedBox(width: Space.xs),
                  Flexible(
                    child: Text(
                      entered ? "You're in" : 'No entry yet',
                      style: t.labelSmall?.copyWith(
                        color: entered ? c.success : c.inkMuted,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ),
                ],
              ),
          ],
        ),
      ),
    );
  }
}

/// The player's latest tickets, each with its four raffle numbers, and the way to all of them.
class _LatestTickets extends StatelessWidget {
  const _LatestTickets({required this.page});

  final TicketPage page;

  @override
  Widget build(BuildContext context) {
    final t = Theme.of(context).textTheme;
    final shown = page.tickets.take(3).toList();
    final inPlay = page.tickets.where(stillInPlay).length;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            Expanded(
              child: Semantics(header: true, child: Text('Your latest tickets', style: t.titleMedium)),
            ),
            if (inPlay > 0)
              StatusPill(
                tone: StatusTone.pending,
                compact: true,
                label: page.nextBefore == null ? '$inPlay in play' : '$inPlay+ in play',
              ),
          ],
        ),
        const SizedBox(height: Space.sm),
        for (final ticket in shown) ...[
          TicketStub(ticket: ticket, compact: true, onTap: () => context.go('/tickets/${ticket.id}')),
          const SizedBox(height: Space.sm),
        ],
        Align(
          alignment: Alignment.centerLeft,
          child: TextButton(onPressed: () => context.go('/tickets/mine'), child: const Text('All my tickets')),
        ),
      ],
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
            Icons.event_repeat_rounded,
            "Each ticket is one entry in today's, this week's, this month's and this quarter's draw (Nairobi time). "
            'Winning one draw does not take it out of the others.',
          ),
          point(
            Icons.pin_outlined,
            'In each draw the ticket has its own raffle number. When all four draws are live draws, the four numbers '
            'are given at purchase and all differ; a digital draw gives its number when its entries close. In a live '
            'draw the presenter calls the number on the slip drawn, so listen for the number of that draw.',
            strong: true,
          ),
          point(
            Icons.confirmation_number_outlined,
            'The Unique Ticket Number identifies the ticket for good, for looking it up or verifying it. It is never '
            'called in a draw.',
          ),
          point(
            Icons.verified_outlined,
            'Draws are run in front of two officials, and every result is approved by two before it is published. '
            'The jackpots are on the Draws page.',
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
