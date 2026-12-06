import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../app/theme/tokens.dart';
import '../../../core/formatting/dates.dart';
import '../../../core/formatting/money.dart';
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
import '../../wallet/application/wallet_providers.dart';
import '../application/purchase_controller.dart';
import '../application/tickets_providers.dart';
import '../domain/purchase_eligibility.dart';
import '../domain/ticket_models.dart';
import 'purchase_status_panel.dart';
import 'ticket_copy.dart';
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
                  onPressed: quantity > 1 && !flow.busy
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
                  onPressed: quantity < most && !flow.busy
                      ? () => setState(() => _quantity = (_quantity.clamp(1, most) + 1).clamp(1, most))
                      : null,
                  icon: const Icon(Icons.add_rounded),
                ),
              ],
            ),
            const SizedBox(height: Space.lg),
            if (block != null && !flow.busy) ...[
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
            BusyButton(
              label: 'Buy ${quantity == 1 ? 'a ticket' : '$quantity tickets'} · ${formatKes(cfg.priceKes * quantity)}',
              icon: Icons.confirmation_number_rounded,
              busy: flow.stage == PurchaseStage.submitting,
              onPressed: block != null || flow.busy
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
                    buyCard(),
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
                        Text('closes ${formatEat(j.closesAt)}', style: t.bodySmall?.copyWith(color: c.onHeroMuted)),
                      ],
                    ),
                  ),
                ),
            ],
          ),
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
            'Winners are picked from public drand randomness and a sealed seed, and two officials sign every draw.',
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
