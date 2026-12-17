import 'package:flutter/material.dart';
import 'package:go_router/go_router.dart';

import '../../../app/theme/tokens.dart';
import '../../../core/api/api_failure.dart';
import '../../../core/formatting/money.dart';
import '../../../core/widgets/failure_text.dart';
import '../../../core/widgets/icon_disc.dart';
import '../application/purchase_controller.dart';
import 'widgets/purchased_tickets.dart';

/// Tells the player, in words, where a purchase stands, and shows the tickets once the server issued them.
class PurchaseStatusPanel extends StatelessWidget {
  const PurchaseStatusPanel({
    super.key,
    required this.flow,
    required this.onDone,
    required this.onCheckAgain,
    required this.onForget,
    required this.onSetAside,
  });

  final PurchaseFlow flow;
  final VoidCallback onDone;
  final VoidCallback onCheckAgain;
  final VoidCallback onForget;
  final VoidCallback onSetAside;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme;
    final child = switch (flow.stage) {
      PurchaseStage.idle => const SizedBox.shrink(key: ValueKey('idle')),
      PurchaseStage.submitting => _Panel(
        key: const ValueKey('submitting'),
        icon: Icons.confirmation_number_outlined,
        tone: c.pending,
        title: flow.quantity == 1 ? 'Buying your ticket…' : 'Buying your ${flow.quantity} tickets…',
        busy: true,
        children: const [],
      ),
      // no big panel: a short line that the purchase went through, then the tickets the server issued
      PurchaseStage.confirmed => Column(
        key: ValueKey('confirmed-${flow.result!.id}'),
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Semantics(
            liveRegion: true,
            container: true,
            child: Row(
              children: [
                ExcludeSemantics(child: Icon(Icons.check_circle_rounded, size: 20, color: c.success)),
                const SizedBox(width: Space.sm),
                Expanded(
                  child: Semantics(
                    header: true,
                    child: Text(
                      flow.result!.quantity == 1 ? 'Ticket bought' : '${flow.result!.quantity} tickets bought',
                      style: t.titleMedium?.copyWith(fontWeight: FontWeight.w700),
                    ),
                  ),
                ),
                TextButton(onPressed: onDone, child: const Text('Done')),
              ],
            ),
          ),
          if (flow.recovered)
            Padding(
              padding: const EdgeInsets.only(bottom: Space.sm),
              child: Text(
                'We confirmed this after the connection dropped. You were charged once.',
                style: t.bodySmall?.copyWith(color: c.pending),
              ),
            ),
          const SizedBox(height: Space.xs),
          PurchasedTickets(
            tickets: flow.result!.tickets,
            entries: flow.result!.entryCounts,
            paidKes: flow.result!.totalKes,
          ),
          const SizedBox(height: Space.sm),
          Text(
            'Paid ${formatKes(flow.result!.totalKes)} from your wallet · balance now ${formatKes(flow.result!.balanceKes)}',
            style: t.bodySmall?.copyWith(color: c.inkMuted),
          ),
          Align(
            alignment: Alignment.centerLeft,
            child: TextButton(onPressed: () => context.go('/tickets/mine'), child: const Text('All my tickets')),
          ),
        ],
      ),
      PurchaseStage.refused => _refused(context, flow.failure!),
      PurchaseStage.uncertain => _uncertain(context),
    };
    return AnimatedSwitcher(
      duration: context.reduceMotion ? Duration.zero : Motion.emphasis,
      switchInCurve: Motion.enter,
      switchOutCurve: Motion.exit,
      child: child,
    );
  }

  Widget _refused(BuildContext context, ApiFailure failure) {
    final d = describeFailure(failure);
    final t = Theme.of(context).textTheme;
    final route = switch (failure) {
      ProblemFailure(slug: 'insufficient-funds' || 'phone-not-verified') => ('Top up', '/wallet/top-up'),
      ProblemFailure(slug: 'kyc-required') => ('Verify my ID', '/account/verify'),
      ProblemFailure(slug: 'spend-limit' || 'loss-limit' || 'session-limit') => ('See my limits', '/account/limits'),
      _ => null,
    };
    return _Panel(
      key: const ValueKey('refused'),
      icon: Icons.error_rounded,
      tone: context.colors.error,
      title: d.title,
      children: [
        if (d.detail != null) Text(d.detail!, style: t.bodyMedium),
        Text(
          flow.recovered
              ? 'This answers a check of an earlier purchase. If that one did go through, it shows in My tickets.'
              : 'No ticket was bought and nothing was charged.',
          style: t.bodySmall,
        ),
        const SizedBox(height: Space.md),
        Wrap(
          spacing: Space.sm,
          children: [
            if (route != null) OutlinedButton(onPressed: () => context.go(route.$2), child: Text(route.$1)),
            TextButton(onPressed: onDone, child: const Text('OK')),
          ],
        ),
      ],
    );
  }

  Widget _uncertain(BuildContext context) {
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    if (flow.needsConsent) {
      return _Panel(
        key: const ValueKey('consent'),
        icon: Icons.schedule_rounded,
        tone: c.pending,
        title: "An earlier purchase didn't finish",
        children: [
          Text(
            'The app lost the answer to a purchase you started earlier. Checking asks the server about that same '
            'purchase: if it went through you will see its tickets; if it never arrived, checking completes it — '
            'charged once.',
            style: t.bodyMedium,
          ),
          const SizedBox(height: Space.md),
          Wrap(
            spacing: Space.sm,
            children: [
              FilledButton(onPressed: flow.checking ? null : onCheckAgain, child: const Text('Check that purchase')),
              TextButton(onPressed: flow.checking ? null : onForget, child: const Text('Forget it')),
            ],
          ),
          Text('If you forget it, tickets that were bought still show in My tickets.', style: t.bodySmall),
        ],
      );
    }
    return _Panel(
      key: const ValueKey('uncertain'),
      icon: Icons.schedule_rounded,
      tone: c.pending,
      title: "We're checking whether your purchase went through",
      busy: flow.checking || !flow.autoChecksExhausted,
      children: [
        Text(
          "The connection dropped before the server's answer arrived. Every check refers to the same purchase, so you "
          'can never be charged twice.',
          style: t.bodyMedium,
        ),
        if (!flow.checking && flow.autoChecksExhausted) ...[
          const SizedBox(height: Space.sm),
          Text("We couldn't confirm it yet. It is safe to leave and come back.", style: t.bodySmall),
          Wrap(
            spacing: Space.sm,
            children: [
              OutlinedButton(onPressed: onCheckAgain, child: const Text('Check again')),
              TextButton(onPressed: onSetAside, child: const Text('Set aside for now')),
            ],
          ),
        ],
      ],
    );
  }
}

class _Panel extends StatelessWidget {
  const _Panel({
    super.key,
    required this.icon,
    required this.tone,
    required this.title,
    required this.children,
    this.busy = false,
  });

  final IconData icon;
  final Color tone;
  final String title;
  final List<Widget> children;
  final bool busy;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    return Container(
      padding: const EdgeInsets.all(Space.xl),
      decoration: BoxDecoration(
        color: c.surface,
        borderRadius: BorderRadius.circular(Radii.card),
        border: Border.all(color: tone.withValues(alpha: 0.45)),
        boxShadow: Elevation.card(c),
      ),
      child: Semantics(
        liveRegion: true,
        container: true,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                if (busy)
                  SizedBox.square(dimension: 24, child: CircularProgressIndicator(strokeWidth: 2.5, color: tone))
                else
                  IconDisc(icon: icon, color: tone),
                const SizedBox(width: Space.md),
                Expanded(
                  child: Semantics(header: true, child: Text(title, style: Theme.of(context).textTheme.titleMedium)),
                ),
              ],
            ),
            if (children.isNotEmpty) const SizedBox(height: Space.md),
            ...children,
          ],
        ),
      ),
    );
  }
}
