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

/// One ticket: its number and when it was bought, then each of its four draws in turn: the period it covers, when its
/// entries close and it is drawn, and where the ticket stands in it.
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
                    const SizedBox(height: Space.lg),
                    Padding(
                      padding: const EdgeInsets.only(bottom: Space.md),
                      child: Text(
                        'The raffle ticket number above is yours for good. In each draw the ticket also has a '
                        'draw-entry number of its own: in a physical draw, that number (never the raffle ticket number) '
                        'is printed on an anonymous slip and called out if it is drawn.',
                        style: Theme.of(context).textTheme.bodySmall,
                      ),
                    ),
                    AppCard(
                      title: 'The four draws this ticket is in',
                      icon: Icons.emoji_events_outlined,
                      padding: const EdgeInsets.fromLTRB(Space.lg, Space.lg, Space.lg, Space.sm),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          for (final (i, p) in t.draws.indexed)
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
    final when = open
        ? 'Entries close at midnight after ${formatDay(p.periodEnd)}; drawn on ${drawDayText(p)}'
        : 'Drawn on ${drawDayText(p)}';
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
                  if (p.entryRef != null)
                    Text(
                      p.physical
                          ? 'Draw-entry number ${p.entryRef} · on its printed slip in this draw'
                          : 'Draw-entry number ${p.entryRef}',
                      style: t.bodySmall?.copyWith(fontWeight: FontWeight.w700),
                    )
                  else if (!refunded && entryAwaited(p))
                    Text(
                      'Draw-entry number pending · given when entries close',
                      style: t.bodySmall?.copyWith(color: c.inkMuted),
                    ),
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
