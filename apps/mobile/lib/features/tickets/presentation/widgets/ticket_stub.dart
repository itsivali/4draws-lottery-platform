import 'package:flutter/material.dart';

import '../../../../app/theme/tokens.dart';
import '../../../../core/formatting/dates.dart';
import '../../../../core/formatting/money.dart';
import '../../../../core/widgets/status_pill.dart';
import '../../domain/ticket_models.dart';
import '../ticket_copy.dart';

/// A ticket as a printed raffle stub: a brand band with its state, the number large (read character by character by
/// screen readers), when it was bought, then below a perforation the four draws it is in, each with its period, when
/// and where the ticket stands in it (the detail screen adds when each is drawn). The draws show in lists too ([compact]): a player always sees which
/// draws a ticket belongs to.
class TicketStub extends StatelessWidget {
  const TicketStub({super.key, required this.ticket, this.onTap, this.compact = false});

  final Ticket ticket;
  final VoidCallback? onTap;

  /// Smaller, for lists: a smaller number.
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme;
    final spoken = ticket.number.replaceAll('-', ' ').split('').join(' ');
    final live = stillInPlay(ticket);
    final body = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        // the band: whose ticket, and its state at a glance
        Container(
          padding: const EdgeInsets.symmetric(horizontal: Space.lg, vertical: Space.sm),
          decoration: BoxDecoration(gradient: LinearGradient(colors: [c.heroStart, c.heroEnd])),
          child: Row(
            children: [
              ExcludeSemantics(child: Icon(Icons.confirmation_number_rounded, size: 18, color: c.onHero)),
              const SizedBox(width: Space.sm),
              Expanded(
                child: Text(
                  '4DRAWS TICKET',
                  style: t.labelMedium?.copyWith(color: c.onHero, letterSpacing: 1.6, fontWeight: FontWeight.w700),
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
              const SizedBox(width: Space.sm),
              // the state keeps its place on the right; at large text sizes the brand name gives way first
              ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 180),
                child: _BandState(ticket: ticket, live: live),
              ),
            ],
          ),
        ),
        Padding(
          padding: EdgeInsets.fromLTRB(Space.lg, Space.md, Space.lg, compact ? Space.md : Space.lg),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              ExcludeSemantics(
                child: Text('TICKET NUMBER', style: t.labelSmall?.copyWith(color: c.inkMuted, letterSpacing: 1.4)),
              ),
              Semantics(
                label: 'Ticket number $spoken',
                excludeSemantics: true,
                child: FittedBox(
                  fit: BoxFit.scaleDown,
                  alignment: Alignment.centerLeft,
                  child: Text(
                    ticket.number,
                    style: (compact ? t.titleLarge : t.headlineMedium)?.copyWith(
                      // the bundled sans with even-width figures: Crockford numbers have no I, L, O or U to confuse
                      fontFamily: AppType.body,
                      fontFeatures: const [FontFeature.tabularFigures()],
                      letterSpacing: 2,
                      fontWeight: FontWeight.w700,
                    ),
                  ),
                ),
              ),
              const SizedBox(height: Space.xs),
              Text('${formatKes(ticket.priceKes)} · bought ${formatEat(ticket.purchasedAt)}', style: t.bodySmall),
              const SizedBox(height: Space.md),
              _Perforation(color: c.border),
              const SizedBox(height: Space.md),
              Semantics(
                container: true,
                label: 'In four draws',
                child: _DrawGrid(ticket: ticket, compact: compact),
              ),
            ],
          ),
        ),
      ],
    );
    return Material(
      color: c.surface,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(Radii.card),
        side: BorderSide(color: c.border),
      ),
      clipBehavior: Clip.antiAlias,
      child: onTap == null ? body : InkWell(onTap: onTap, child: body),
    );
  }
}

/// The ticket's state on the band: refunded, won, still in play, or finished.
class _BandState extends StatelessWidget {
  const _BandState({required this.ticket, required this.live});

  final Ticket ticket;
  final bool live;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme;
    final won = ticket.wonKes > 0 && !ticket.refunded;
    final (IconData icon, String text) = ticket.refunded
        ? (Icons.undo_rounded, 'Refunded')
        : won
        ? (Icons.emoji_events_rounded, 'Won ${formatKes(ticket.wonKes)}')
        : live
        ? (Icons.hourglass_top_rounded, 'In play')
        : (Icons.check_rounded, 'All drawn');
    final fg = won ? c.ink : c.onHero;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: Space.sm, vertical: Space.xxs),
      decoration: BoxDecoration(
        color: won ? c.gold : c.onHero.withValues(alpha: 0.16),
        borderRadius: BorderRadius.circular(999),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          ExcludeSemantics(child: Icon(icon, size: 14, color: fg)),
          const SizedBox(width: Space.xs),
          Flexible(
            child: Text(
              text,
              style: t.labelSmall?.copyWith(color: fg, fontWeight: FontWeight.w700),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
            ),
          ),
        ],
      ),
    );
  }
}

/// The four draws, two by two (four across when there is room).
class _DrawGrid extends StatelessWidget {
  const _DrawGrid({required this.ticket, required this.compact});

  final Ticket ticket;
  final bool compact;

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, box) {
      final across = box.maxWidth >= 560 ? 4 : 2;
      final width = (box.maxWidth - Space.sm * (across - 1)) / across;
      return Wrap(
        spacing: Space.sm,
        runSpacing: Space.sm,
        children: [
          for (final p in ticket.draws)
            SizedBox(
              width: width,
              child: _DrawTile(p: p, compact: compact, refunded: ticket.refunded),
            ),
        ],
      );
    },
  );
}

class _DrawTile extends StatelessWidget {
  const _DrawTile({required this.p, required this.compact, required this.refunded});

  final Participation p;
  final bool compact;
  final bool refunded;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme;
    final (tone, icon, text) = refunded
        ? (StatusTone.neutral, Icons.undo_rounded, 'Left the draw')
        : participationTile(p);
    final (color, _) = tone.resolve(c);
    final won = p.won && !refunded;
    final fg = won ? c.goldText : color;
    return MergeSemantics(
      child: Container(
        padding: const EdgeInsets.all(Space.sm),
        decoration: BoxDecoration(
          color: won ? c.gold.withValues(alpha: 0.18) : c.surfaceMuted,
          borderRadius: BorderRadius.circular(Radii.sm),
          border: Border.all(color: won ? c.gold : c.border),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(drawTypeShort(p.type), style: t.labelLarge?.copyWith(fontWeight: FontWeight.w700)),
            Text(drawPeriodShort(p), style: t.bodySmall?.copyWith(color: c.inkMuted), maxLines: 1),
            if (p.entryRef != null)
              Semantics(
                label: 'Draw-entry number ${p.entryRef!.split('').join(' ')}',
                excludeSemantics: true,
                child: Text(
                  entryLabel(p)!,
                  style: t.labelMedium?.copyWith(
                    fontFamily: AppType.body,
                    fontFeatures: const [FontFeature.tabularFigures()],
                    letterSpacing: 1.2,
                    fontWeight: FontWeight.w700,
                  ),
                  maxLines: 1,
                ),
              ),
            const SizedBox(height: Space.xs),
            Row(
              children: [
                ExcludeSemantics(child: Icon(icon, size: 14, color: fg)),
                const SizedBox(width: Space.xs),
                Flexible(
                  child: Text(
                    text,
                    style: t.labelMedium?.copyWith(color: fg, fontWeight: FontWeight.w600),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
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

class _Perforation extends StatelessWidget {
  const _Perforation({required this.color});

  final Color color;

  @override
  Widget build(BuildContext context) => ExcludeSemantics(
    child: LayoutBuilder(
      builder: (context, box) {
        final n = (box.maxWidth / 10).floor();
        return Row(
          mainAxisAlignment: MainAxisAlignment.spaceBetween,
          children: [for (var i = 0; i < n; i++) Container(width: 5, height: 2, color: color)],
        );
      },
    ),
  );
}
