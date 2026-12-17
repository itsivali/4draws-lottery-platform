import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../app/theme/tokens.dart';
import '../../../core/formatting/dates.dart';
import '../../../core/formatting/money.dart';
import '../../../core/widgets/app_card.dart';
import '../../../core/widgets/async_view.dart';
import '../../../core/widgets/content_frame.dart';
import '../../../core/widgets/status_pill.dart';
import '../../draws/presentation/draw_copy.dart';
import '../application/tickets_providers.dart';
import '../domain/ticket_models.dart';
import 'ticket_copy.dart';
import 'widgets/ticket_stub.dart';

/// One ticket: the ticket itself (its four raffle numbers first, then its Unique Ticket Number and purchase), what its
/// numbers are (only as far as the server's data supports), then where each of its four draws stands: its steps from
/// open entries to published results, when it closes and is drawn, and the outcome, opening on the result and
/// certificate once drawn. The raffle numbers are not repeated below the ticket.
class TicketDetailScreen extends ConsumerWidget {
  const TicketDetailScreen({super.key, required this.id});

  final String id;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final ticket = ref.watch(ticketProvider(id));
    return Scaffold(
      appBar: AppBar(title: Semantics(header: true, child: const Text('Ticket'))),
      body: SafeArea(
        top: false,
        child: ListView(
          padding: const EdgeInsets.fromLTRB(Space.lg, Space.lg, Space.lg, Space.xxl),
          children: [
            ContentFrame(
              child: AsyncView(
                value: ticket,
                what: 'this ticket',
                onRetry: () => ref.invalidate(ticketProvider(id)),
                data: (t) => Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    TicketStub(ticket: t),
                    const SizedBox(height: Space.md),
                    _NumberingNote(ticket: t),
                    const SizedBox(height: Space.lg),
                    AppCard(
                      title: 'Where each draw stands',
                      icon: Icons.timeline_rounded,
                      padding: const EdgeInsets.fromLTRB(Space.lg, Space.lg, Space.lg, Space.sm),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          for (final (i, p) in drawsInOrder(t).indexed)
                            _DrawRow(p: p, refunded: t.refunded, last: i == t.draws.length - 1),
                        ],
                      ),
                    ),
                    if (t.refunded) ...[
                      const SizedBox(height: Space.lg),
                      StatusPill(
                        tone: StatusTone.warning,
                        label: 'Refunded to your wallet ${t.refundedAt == null ? '' : formatEat(t.refundedAt!)}',
                      ),
                    ],
                  ],
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// One draw on a timeline: a dot (gold when the ticket won), the draw and its period, when it closes and is drawn,
/// and the outcome; a drawn draw opens on tap.
class _DrawRow extends StatelessWidget {
  const _DrawRow({required this.p, required this.refunded, required this.last});

  final Participation p;
  final bool refunded;
  final bool last;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme;
    final (tone, icon, text) = refunded
        ? (StatusTone.neutral, Icons.undo_rounded, 'Left the draw when refunded')
        : participationTile(p);
    final (color, _) = tone.resolve(c);
    final won = p.won && !refunded;
    final open = const {'scheduled', 'open'}.contains(p.drawStatus);
    // a digital draw is drawn on a day at 9:00; a live one from a day on, or digitally if it fell back
    final drawn = p.physical ? 'drawn ${drawDayText(p)}' : 'drawn on ${drawDayText(p)}';
    final when = open
        ? 'Entries close at midnight after ${formatDay(p.periodEnd)}; $drawn'
        : '${drawn[0].toUpperCase()}${drawn.substring(1)}';
    final row = Padding(
      padding: const EdgeInsets.only(bottom: Space.md),
      child: IntrinsicHeight(
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            SizedBox(
              width: 28,
              child: Column(
                children: [
                  Container(
                    width: 28,
                    height: 28,
                    decoration: BoxDecoration(
                      color: won ? c.gold : color.withValues(alpha: 0.14),
                      shape: BoxShape.circle,
                    ),
                    alignment: Alignment.center,
                    child: ExcludeSemantics(child: Icon(icon, size: 16, color: won ? c.ink : color)),
                  ),
                  if (!last) Expanded(child: Container(width: 2, color: c.border)),
                ],
              ),
            ),
            const SizedBox(width: Space.md),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(drawTypeLabel(p.type), style: t.titleSmall),
                  Text(formatPeriod(p.periodStart, p.periodEnd), style: t.bodySmall?.copyWith(color: c.inkMuted)),
                  if (!refunded) ...[const SizedBox(height: Space.xs), _Steps(p: p), const SizedBox(height: Space.xs)],
                  if (!refunded) Text(when, style: t.bodySmall?.copyWith(color: c.inkMuted)),
                  const SizedBox(height: Space.xs),
                  Text(
                    won ? 'Won prize ${p.prizeRank} · ${formatKes(p.prizeKes ?? 0)}' : text,
                    style: t.labelLarge?.copyWith(color: won ? c.goldText : color, fontWeight: FontWeight.w700),
                  ),
                ],
              ),
            ),
            if (p.drawId != null && !open)
              ExcludeSemantics(child: Icon(Icons.chevron_right_rounded, color: c.inkMuted)),
          ],
        ),
      ),
    );
    if (p.drawId == null || open) return MergeSemantics(child: row);
    return MergeSemantics(
      child: InkWell(
        borderRadius: BorderRadius.circular(Radii.sm),
        onTap: () => context.go('/draws/${p.drawId}'),
        child: row,
      ),
    );
  }
}

/// What the ticket's raffle numbers are, from the server's data (ADR 0062).
class _NumberingNote extends StatelessWidget {
  const _NumberingNote({required this.ticket});

  final Ticket ticket;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final (icon, text) = numberingNote(ticket);
    return MergeSemantics(
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          ExcludeSemantics(child: Icon(icon, size: 18, color: c.inkMuted)),
          const SizedBox(width: Space.sm),
          Expanded(
            child: Text(
              '$text Each raffle number belongs to one draw and is called only in it; the Unique Ticket Number is '
              'never called.',
              style: Theme.of(context).textTheme.bodySmall,
            ),
          ),
        ],
      ),
    );
  }
}

/// A draw's steps, done, current or to come, in a line that wraps.
class _Steps extends StatelessWidget {
  const _Steps({required this.p});

  final Participation p;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme.labelSmall;
    final steps = drawSteps(p);
    final now = steps.where((s) => s.$3).map((s) => s.$1).firstOrNull;
    return Semantics(
      label:
          'Steps: ${steps.map((s) => s.$1).join(', ')}.'
          '${now != null ? ' Now: $now.' : (steps.every((s) => s.$2) ? ' All done.' : '')}',
      child: ExcludeSemantics(
        child: Wrap(
          spacing: Space.xs,
          runSpacing: Space.xs,
          children: [
            for (final (label, done, current) in steps)
              Container(
                padding: const EdgeInsets.symmetric(horizontal: Space.sm, vertical: 2),
                decoration: BoxDecoration(
                  color: current ? c.primary.withValues(alpha: 0.12) : null,
                  border: Border.all(color: current ? c.primary : c.border),
                  borderRadius: BorderRadius.circular(Radii.sm),
                ),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(
                      done
                          ? Icons.check_rounded
                          : (current ? Icons.radio_button_checked_rounded : Icons.circle_outlined),
                      size: 12,
                      color: done || current ? c.primary : c.inkMuted,
                    ),
                    const SizedBox(width: 4),
                    // at large text on a narrow phone a step wraps inside its chip instead of running off it
                    Flexible(
                      child: Text(label, style: t?.copyWith(color: done || current ? c.ink : c.inkMuted)),
                    ),
                  ],
                ),
              ),
          ],
        ),
      ),
    );
  }
}
