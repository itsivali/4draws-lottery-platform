import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../../../../app/theme/tokens.dart';
import '../../../../core/formatting/dates.dart';
import '../../../../core/formatting/money.dart';
import '../../../../core/widgets/status_pill.dart';
import '../../../draws/domain/draw_models.dart';
import '../../domain/ticket_models.dart';
import '../ticket_copy.dart';

/// A ticket as an official raffle ticket, the one design used wherever a ticket is shown (purchase confirmation, the
/// M-Pesa result, My tickets, the ticket's own page):
///
/// 1. a brand band ("4DRAWS RAFFLE TICKET") with the ticket's state;
/// 2. the raffle ticket number, large (read character by character by screen readers) — the ticket's own number for
///    good, not a draw-entry number;
/// 3. when it was bought (the server's record, in Nairobi time) and its price;
/// 4. below a perforation, what it gave each of the four jackpots (its own configuration's figures);
/// 5. its four draw entries, one in each draw, each with its draw-entry number once given (else "pending");
/// 6. a footer saying what the ticket is, and that it is not a promise of a win.
///
/// Lists show it [compact]: the number, when it was bought, and the four draws, without the jackpot figures or footer.
class TicketStub extends StatelessWidget {
  const TicketStub({super.key, required this.ticket, this.onTap, this.compact = false});

  final Ticket ticket;
  final VoidCallback? onTap;

  /// Smaller, for lists.
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme;
    final live = stillInPlay(ticket);
    final label = t.labelSmall?.copyWith(color: c.inkMuted, letterSpacing: 1.4, fontWeight: FontWeight.w600);
    final contributions = ticket.jackpotContributions;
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
                // shrinks rather than cuts beside a long state such as "Won KES 1,250"
                child: FittedBox(
                  fit: BoxFit.scaleDown,
                  alignment: Alignment.centerLeft,
                  child: Text(
                    '4DRAWS RAFFLE TICKET',
                    style: t.labelMedium?.copyWith(color: c.onHero, letterSpacing: 1.4, fontWeight: FontWeight.w700),
                    maxLines: 1,
                  ),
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
              ExcludeSemantics(child: Text('RAFFLE TICKET NUMBER', style: label)),
              Row(
                children: [
                  Expanded(
                    child: TicketNumberText(number: ticket.number, compact: compact),
                  ),
                  if (!compact) _CopyNumber(number: ticket.number),
                ],
              ),
              const SizedBox(height: Space.sm),
              if (compact)
                Semantics(
                  label: 'Purchased ${formatEatLongDate(ticket.purchasedAt)}, ${formatEatClock(ticket.purchasedAt)}',
                  excludeSemantics: true,
                  child: Text(
                    '${formatEatStamp(ticket.purchasedAt)} · ${formatKes(ticket.priceKes)}',
                    style: t.bodySmall,
                  ),
                )
              else
                _Purchased(ticket: ticket, label: label),
              const SizedBox(height: Space.md),
              _Perforation(color: c.border),
              const SizedBox(height: Space.md),
              if (!compact && contributions != null) ...[
                ExcludeSemantics(child: Text('JACKPOT CONTRIBUTIONS FROM THIS TICKET', style: label)),
                const SizedBox(height: Space.sm),
                Semantics(
                  container: true,
                  label: 'What this ticket added to each jackpot',
                  child: _Contributions(contributions: contributions),
                ),
                const SizedBox(height: Space.lg),
              ],
              ExcludeSemantics(
                child: Text(
                  ticket.draws.length == 1 ? '1 DRAW ENTRY' : '${ticket.draws.length} DRAW ENTRIES',
                  style: label,
                ),
              ),
              if (!compact)
                Text(
                  'One entry in each draw. A draw-entry number is this ticket\'s number in that one draw.',
                  style: t.bodySmall?.copyWith(color: c.inkMuted),
                ),
              const SizedBox(height: Space.sm),
              Semantics(
                container: true,
                label: ticket.draws.length == 1
                    ? '1 draw entry'
                    : '${ticket.draws.length} draw entries, one in each draw',
                child: _DrawGrid(ticket: ticket, compact: compact),
              ),
              if (!compact) ...[
                const SizedBox(height: Space.md),
                Text(ticketFooter, style: t.bodySmall?.copyWith(color: c.inkMuted)),
              ],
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

/// The footer of a full ticket: what it is, and no promise of a win.
const ticketFooter =
    'This ticket is one entry in each of the four draws above. Winners are drawn from all the entries in each draw; '
    'a ticket does not guarantee a prize.';

/// A raffle ticket number, whole, in even-width characters; read out character by character.
class TicketNumberText extends StatelessWidget {
  const TicketNumberText({super.key, required this.number, this.compact = false});

  final String number;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final t = Theme.of(context).textTheme;
    final spoken = number.replaceAll('-', ' ').split('').join(' ');
    return Semantics(
      label: 'Raffle ticket number $spoken',
      excludeSemantics: true,
      child: FittedBox(
        // never cut: a narrow screen or a large text size shrinks the number instead
        fit: BoxFit.scaleDown,
        alignment: Alignment.centerLeft,
        child: Text(
          number,
          maxLines: 1,
          softWrap: false,
          style: (compact ? t.titleLarge : t.headlineMedium)?.copyWith(
            // the bundled sans with even-width figures: Crockford numbers have no I, L, O or U to confuse
            fontFamily: AppType.body,
            fontFeatures: const [FontFeature.tabularFigures()],
            letterSpacing: 2,
            fontWeight: FontWeight.w700,
          ),
        ),
      ),
    );
  }
}

class _CopyNumber extends StatelessWidget {
  const _CopyNumber({required this.number});

  final String number;

  @override
  Widget build(BuildContext context) => IconButton(
    tooltip: 'Copy ticket number',
    icon: const Icon(Icons.copy_rounded, size: 20),
    onPressed: () async {
      await Clipboard.setData(ClipboardData(text: number));
      if (!context.mounted) return;
      ScaffoldMessenger.maybeOf(context)?.showSnackBar(SnackBar(content: Text('Copied $number')));
    },
  );
}

/// When the ticket was bought (the server's record, Nairobi time) and its price.
class _Purchased extends StatelessWidget {
  const _Purchased({required this.ticket, required this.label});

  final Ticket ticket;
  final TextStyle? label;

  @override
  Widget build(BuildContext context) {
    final t = Theme.of(context).textTheme;
    final date = formatEatLongDate(ticket.purchasedAt);
    final time = formatEatClock(ticket.purchasedAt);
    return Wrap(
      spacing: Space.xl,
      runSpacing: Space.sm,
      children: [
        MergeSemantics(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text('PURCHASED', style: label),
              Text(date, style: t.titleSmall?.copyWith(fontWeight: FontWeight.w700)),
              Text(time, style: t.bodyMedium),
            ],
          ),
        ),
        MergeSemantics(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text('TICKET PRICE', style: label),
              Text(formatKes(ticket.priceKes), style: t.titleSmall?.copyWith(fontWeight: FontWeight.w700)),
            ],
          ),
        ),
      ],
    );
  }
}

/// What the ticket gave each of the four jackpots, two by two (four across when there is room).
class _Contributions extends StatelessWidget {
  const _Contributions({required this.contributions});

  final JackpotContributions contributions;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme;
    return LayoutBuilder(
      builder: (context, box) {
        final across = box.maxWidth >= 560 ? 4 : 2;
        final width = (box.maxWidth - Space.sm * (across - 1)) / across;
        return Wrap(
          spacing: Space.sm,
          runSpacing: Space.sm,
          children: [
            for (final type in DrawType.values)
              SizedBox(
                width: width,
                child: MergeSemantics(
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: Space.sm, vertical: Space.xs),
                    decoration: BoxDecoration(
                      color: c.primaryContainer.withValues(alpha: 0.5),
                      borderRadius: BorderRadius.circular(Radii.sm),
                    ),
                    child: Row(
                      children: [
                        Expanded(
                          child: Text(
                            drawTypeShort(type),
                            style: t.labelLarge,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                          ),
                        ),
                        Text(
                          formatKes(contributions.of(type)),
                          style: t.labelLarge?.copyWith(
                            fontWeight: FontWeight.w700,
                            fontFeatures: const [FontFeature.tabularFigures()],
                          ),
                        ),
                      ],
                    ),
                  ),
                ),
              ),
          ],
        );
      },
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
                child: FittedBox(
                  fit: BoxFit.scaleDown,
                  alignment: Alignment.centerLeft,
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
              )
            else if (!refunded && entryAwaited(p))
              Text(
                entryPending,
                style: t.labelMedium?.copyWith(color: c.inkMuted, fontStyle: FontStyle.italic),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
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
