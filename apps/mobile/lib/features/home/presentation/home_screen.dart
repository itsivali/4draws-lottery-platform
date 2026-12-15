import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../app/theme/tokens.dart';
import '../../../core/formatting/dates.dart';
import '../../../core/formatting/money.dart';
import '../../../core/widgets/app_card.dart';
import '../../../core/widgets/async_view.dart';
import '../../../core/widgets/brand_mark.dart';
import '../../../core/widgets/coin.dart';
import '../../../core/widgets/content_frame.dart';
import '../../../core/widgets/glow.dart';
import '../../../core/widgets/hero_card.dart';
import '../../../core/widgets/inline_banner.dart';
import '../../../core/widgets/motion.dart';
import '../../../core/widgets/reveal.dart';
import '../../../core/widgets/skeleton.dart';
import '../../../core/widgets/status_pill.dart';
import '../../account/application/account_providers.dart';
import '../../account/domain/account_models.dart';
import '../../draws/application/draws_providers.dart';
import '../../draws/presentation/draws_screen.dart';
import '../../status/operating_status.dart';
import '../../tickets/application/tickets_providers.dart';
import '../../tickets/presentation/jackpot_growth.dart';
import '../../tickets/presentation/ticket_copy.dart';
import '../../wallet/application/wallet_providers.dart';

class HomeScreen extends ConsumerWidget {
  const HomeScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final wide = widthClassOf(context) == WidthClass.expanded;
    final account = ref.watch(accountProvider);
    final wallet = ref.watch(walletStatementProvider);
    final cards = <Widget>[
      _Greeting(name: account.value?.firstName),
      // only when there is something to say: a demo or a stopped service (S8)
      if (ref.watch(operatingModeProvider).value case 'sandbox' || 'disabled') const OperatingModeBanner(),
      // an account from before sign-up asked for them is asked until it gives them (owner, 2026-10-31)
      if (account.value?.needsIdentity ?? false)
        InlineBanner(
          tone: StatusTone.warning,
          icon: Icons.badge_outlined,
          title: 'Add your names and ID number',
          message:
              'Your account has none yet. They must match your national ID and M-Pesa; staff check them before '
              'your first withdrawal.',
          actionLabel: 'Add them',
          onAction: () => context.go('/account/details'),
        ),
      if (account.value case final a?) ?_nextStep(context, a, wallet.value?.debtKes ?? 0),
      const _BalanceHero(),
      const _TicketsCard(),
    ];
    final side = const <Widget>[OpenDrawsCard()];
    return Scaffold(
      appBar: AppBar(title: const BrandMark(height: 30)),
      body: SafeArea(
        top: false,
        child: RefreshIndicator(
          onRefresh: () async {
            ref
              ..invalidate(accountProvider)
              ..invalidate(walletStatementProvider)
              ..invalidate(ticketConfigProvider)
              ..invalidate(jackpotsProvider);
            ref.invalidate(drawsProvider);
            await ref.read(drawsProvider.future);
          },
          child: ListView(
            padding: const EdgeInsets.fromLTRB(Space.lg, Space.sm, Space.lg, Space.xxl),
            children: [
              ContentFrame(
                wide: true,
                child: wide
                    ? Row(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Expanded(child: Staggered(children: cards)),
                          const SizedBox(width: Space.xl),
                          Expanded(child: Staggered(children: side)),
                        ],
                      )
                    : Staggered(children: [...cards, ...side]),
              ),
            ],
          ),
        ),
      ),
    );
  }

  /// The one thing to do next, if there is one: confirm the number, wait out a pause, repay, or verify the ID that
  /// withdrawals will need (ADR 0022: identity is checked before the first withdrawal, not before buying tickets).
  Widget? _nextStep(BuildContext context, Account a, int debtKes) {
    final paused = a.restriction;
    final (tone, title, body, action, route) = switch (a) {
      Account(status: 'suspended') => (
        StatusTone.error,
        'Your account is suspended',
        'Tickets, top-ups and withdrawals are paused. Contact support from your account.',
        null,
        null,
      ),
      Account(phoneVerified: false) => (
        StatusTone.pending,
        'Confirm your number',
        'Your first M-Pesa top-up proves the number is yours, and lets you buy tickets.',
        'Top up',
        '/wallet/top-up',
      ),
      _ when paused != null => (
        StatusTone.warning,
        paused.kind == 'self_exclusion' ? 'You are self-excluded' : 'You are taking a break',
        paused.until == null
            ? 'Buying tickets is paused.'
            : 'Buying tickets is paused until ${formatEat(paused.until!)}.',
        null,
        null,
      ),
      _ when debtKes > 0 => (
        StatusTone.warning,
        'Repay a reversed top-up',
        '${formatKes(debtKes)} is owed; your next top-up repays it first, then tickets and withdrawals resume.',
        'Top up',
        '/wallet/top-up',
      ),
      Account(kycStatus: KycStatus.none) => (
        StatusTone.neutral,
        'Verify your identity before you withdraw',
        'Winnings are paid out once staff have checked your national ID. You can buy tickets in the meantime.',
        'Verify my ID',
        '/account/verify',
      ),
      Account(kycStatus: KycStatus.pending || KycStatus.manualReview) => (
        StatusTone.pending,
        'Your ID is being checked',
        'Staff review each ID by hand; withdrawals open once it is approved.',
        null,
        null,
      ),
      Account(kycStatus: KycStatus.rejected) => (
        StatusTone.warning,
        'Your ID was not accepted',
        'Check the details and submit it again before you withdraw.',
        'Submit again',
        '/account/verify',
      ),
      _ => (StatusTone.neutral, null, null, null, null),
    };
    if (title == null) return null;
    return InlineBanner(
      tone: tone,
      title: title,
      message: body,
      actionLabel: action,
      onAction: route == null ? null : () => context.go(route),
    );
  }
}

/// The balance on the indigo hero card: a big numeral beside the turning coin, with the three quick actions under it.
class _BalanceHero extends ConsumerWidget {
  const _BalanceHero();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final wallet = ref.watch(walletStatementProvider);
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    return HeroCard(
      child: AsyncView(
        value: wallet,
        what: 'your balance',
        onRetry: () => ref.invalidate(walletStatementProvider),
        loading: const Skeleton(height: 64, width: 200),
        data: (w) => Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Expanded(
                  child: Text('Confirmed balance', style: t.labelLarge?.copyWith(color: c.onHeroMuted)),
                ),
                RoundIconButton(
                  icon: Icons.arrow_forward_rounded,
                  tooltip: 'Wallet',
                  dark: true,
                  onPressed: () => context.go('/wallet'),
                ),
              ],
            ),
            Row(
              children: [
                Expanded(
                  child: CountUp(
                    key: ValueKey(w.balanceKes),
                    value: w.balanceKes,
                    format: formatKes,
                    builder: (text) => BigAmount(text: text, color: c.onHero, unitColor: c.onHeroMuted),
                  ),
                ),
                const SizedBox(width: Space.sm),
                const Coin3D(size: 56),
              ],
            ),
            if (w.debtKes > 0) ...[
              const SizedBox(height: Space.sm),
              Text(
                'Owed after a reversed top-up: ${formatKes(w.debtKes)}',
                style: t.bodySmall?.copyWith(color: c.onHeroMuted),
              ),
            ],
            const SizedBox(height: Space.lg),
            GlassChipRow(
              chips: [
                (Icons.add_rounded, 'Top up', () => context.go('/wallet/top-up')),
                (Icons.confirmation_number_outlined, 'Tickets', () => context.go('/tickets')),
                (Icons.arrow_outward_rounded, 'Withdraw', () => context.go('/wallet/withdraw')),
              ],
            ),
          ],
        ),
      ),
    );
  }
}

/// A welcome by name (owner, 2026-10-30): "Karibu" is the welcome, the name the player gave at sign-up.
class _Greeting extends StatelessWidget {
  const _Greeting({required this.name});

  final String? name;

  @override
  Widget build(BuildContext context) {
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    return Padding(
      padding: const EdgeInsets.only(left: Space.xs, top: Space.sm),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Semantics(header: true, child: Text(name == null ? 'Karibu' : 'Karibu, $name', style: t.headlineLarge)),
          const SizedBox(height: Space.xs),
          Text('Your wallet, the jackpots and the open draws.', style: t.bodyMedium?.copyWith(color: c.inkMuted)),
        ],
      ),
    );
  }
}

/// The four jackpots as they stand and how many tickets the player can still buy today.
class _TicketsCard extends ConsumerWidget {
  const _TicketsCard();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final jackpots = ref.watch(jackpotsProvider);
    final config = ref.watch(ticketConfigProvider).value;
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    return AppCard(
      title: 'Jackpots',
      icon: Icons.savings_outlined,
      child: AsyncView(
        value: jackpots,
        what: 'the jackpots',
        onRetry: () => ref.invalidate(jackpotsProvider),
        data: (list) => Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final j in list)
              MergeSemantics(
                child: Padding(
                  padding: const EdgeInsets.only(bottom: Space.sm),
                  // the name and amount share a line while they fit and wrap at large text sizes
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      Wrap(
                        alignment: WrapAlignment.spaceBetween,
                        crossAxisAlignment: WrapCrossAlignment.center,
                        spacing: Space.md,
                        children: [
                          Text(drawTypeShort(j.type), style: t.bodyLarge),
                          Text(formatKes(j.jackpotKes), style: t.titleMedium),
                        ],
                      ),
                      Text(jackpotSubline(j, formatEat(j.closesAt)), style: t.bodySmall?.copyWith(color: c.inkMuted)),
                    ],
                  ),
                ),
              ),
            if (addsToAll(list)) Text(everyTicketAdds, style: t.bodySmall?.copyWith(color: c.inkMuted)),
            const SizedBox(height: Space.md),
            FilledButton.icon(
              onPressed: () => context.go('/tickets'),
              icon: const Icon(Icons.confirmation_number_rounded),
              label: Text(
                config == null
                    ? 'Buy tickets'
                    : config.remainingToday > 0
                    ? 'Buy tickets · ${formatKes(config.priceKes)} each'
                    : 'See your tickets',
              ),
            ),
          ],
        ),
      ),
    );
  }
}
