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
/// M-Pesa result, My tickets, the Tickets page, the ticket's own page). Everything on it is the server's record; the
/// app never works out a number.
///
/// 1. a slim brand header ("4DRAWS RAFFLE TICKET") with the ticket's state;
/// 2. **its four raffle numbers**, the largest thing on it: one per draw, each with its draw's name, the number the
///    presenter calls in that draw (a physical draw's given at payment, a digital draw's when its entries close, and
///    "pending" until then, never invented);
/// 3. its Unique Ticket Number: permanent, for looking it up, never a draw number;
/// 4. when it was bought (Nairobi time) and its price;
/// 5. what it gave each of the four jackpots, small, on a neutral panel (its own configuration's figures);
/// 6. a footer.
///
/// Lists show it [compact]: the state, the four raffle numbers, the Unique Ticket Number and when it was bought, and
/// open the full ticket on tap.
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
    final label = t.labelSmall?.copyWith(color: c.inkMuted, letterSpacing: 1.2, fontWeight: FontWeight.w700);
    final contributions = ticket.jackpotContributions;
    final pad = compact ? Space.md : Space.lg;
    final body = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _Header(ticket: ticket, compact: compact),
        Padding(
          padding: EdgeInsets.all(pad),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              // 1. the four raffle numbers
              Semantics(
                header: true,
                child: Text(compact ? 'RAFFLE NUMBERS' : 'YOUR FOUR RAFFLE NUMBERS', style: label),
              ),
              if (!compact)
                Text(
                  'These are the numbers used in their respective draws.',
                  style: t.bodySmall?.copyWith(color: c.inkMuted),
                ),
              const SizedBox(height: Space.sm),
              _RaffleNumbers(ticket: ticket, compact: compact),
              SizedBox(height: compact ? Space.md : Space.lg),
              if (compact)
                _CompactFooter(ticket: ticket, label: label, opens: onTap != null)
              else ...[
                _Perforation(color: c.border),
                const SizedBox(height: Space.lg),
                // 2. the permanent Unique Ticket Number
                _UniqueNumber(number: ticket.number, label: label),
                const SizedBox(height: Space.lg),
                // 3. when it was bought, and its price
                _Purchased(ticket: ticket, label: label),
                // 4. what it gave the jackpots: secondary
                if (contributions != null) ...[
                  const SizedBox(height: Space.lg),
                  _Contributions(contributions: contributions, label: label),
                ],
                const SizedBox(height: Space.lg),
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

/// The footer of a full ticket: what its numbers are, and no promise of a win.
const ticketFooter =
    'Each raffle number belongs to its respective draw. Keep this ticket for your records. A ticket does not '
    'guarantee a prize.';

/// The slim brand header: the name of the ticket and its state (icon and words, never colour alone).
class _Header extends StatelessWidget {
  const _Header({required this.ticket, required this.compact});

  final Ticket ticket;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme;
    final (tone, icon, text) = ticketState(ticket);
    final won = tone == StatusTone.success;
    return Container(
      color: c.primary,
      padding: EdgeInsets.symmetric(horizontal: compact ? Space.md : Space.lg, vertical: Space.sm),
      child: Row(
        children: [
          ExcludeSemantics(child: Icon(Icons.confirmation_number_rounded, size: 18, color: c.onPrimary)),
          const SizedBox(width: Space.sm),
          Expanded(
            // shrinks rather than cuts beside a long state such as "Won KES 1,250"
            child: FittedBox(
              fit: BoxFit.scaleDown,
              alignment: Alignment.centerLeft,
              child: Text(
                '4DRAWS RAFFLE TICKET',
                style: t.labelMedium?.copyWith(color: c.onPrimary, letterSpacing: 1.4, fontWeight: FontWeight.w700),
                maxLines: 1,
              ),
            ),
          ),
          const SizedBox(width: Space.sm),
          ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 180),
            child: Semantics(
              label: 'Ticket status: $text',
              excludeSemantics: true,
              child: Container(
                padding: const EdgeInsets.symmetric(horizontal: Space.sm, vertical: Space.xxs),
                decoration: BoxDecoration(
                  color: won ? c.gold : c.onPrimary.withValues(alpha: 0.16),
                  borderRadius: BorderRadius.circular(Radii.full),
                ),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(icon, size: 14, color: won ? c.ink : c.onPrimary),
                    const SizedBox(width: Space.xs),
                    Flexible(
                      // never cut: "Won KES 1,250" shrinks to fit at large text instead
                      child: FittedBox(
                        fit: BoxFit.scaleDown,
                        alignment: Alignment.centerLeft,
                        child: Text(
                          text,
                          style: t.labelSmall?.copyWith(color: won ? c.ink : c.onPrimary, fontWeight: FontWeight.w700),
                          maxLines: 1,
                        ),
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }
}

/// The four raffle numbers as four blocks: one column on a narrow screen (or at a large text size), two by two on a
/// phone, four across when there is room.
class _RaffleNumbers extends StatelessWidget {
  const _RaffleNumbers({required this.ticket, required this.compact});

  final Ticket ticket;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final draws = drawsInOrder(ticket);
    final scale = MediaQuery.textScalerOf(context).scale(1);
    return LayoutBuilder(
      builder: (context, box) {
        final room = box.maxWidth / scale; // the width at normal text size
        final across = room >= 600
            ? 4
            : room >= (compact ? 200 : 300)
            ? 2
            : 1;
        final width = (box.maxWidth - Space.sm * (across - 1)) / across;
        return Wrap(
          spacing: Space.sm,
          runSpacing: Space.sm,
          children: [
            for (final p in draws)
              SizedBox(
                width: width,
                child: _RaffleNumber(p: p, compact: compact, refunded: ticket.refunded),
              ),
          ],
        );
      },
    );
  }
}

/// One draw's raffle number: the draw's name, the number (or why it is pending), and in full what the number is for
/// and where the ticket stands in that draw.
class _RaffleNumber extends StatelessWidget {
  const _RaffleNumber({required this.p, required this.compact, required this.refunded});

  final Participation p;
  final bool compact;
  final bool refunded;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme;
    final won = p.won && !refunded;
    final (tone, icon, status) = refunded
        ? (StatusTone.neutral, Icons.undo_rounded, 'Left the draw')
        : participationTile(p);
    final (toneColor, _) = tone.resolve(c);
    final ref = p.entryRef;
    final numberStyle = (compact ? t.titleLarge : t.headlineMedium)?.copyWith(
      fontFamily: AppType.body,
      fontFeatures: const [FontFeature.tabularFigures()],
      letterSpacing: compact ? 1.5 : 2.5,
      fontWeight: FontWeight.w700,
      color: refunded ? c.inkMuted : c.ink,
      height: 1.15,
    );
    final Widget number = ref != null
        ? FittedBox(
            // never cut: a narrow block or a large text size shrinks the number instead
            fit: BoxFit.scaleDown,
            alignment: Alignment.centerLeft,
            child: Text(ref, maxLines: 1, softWrap: false, style: numberStyle),
          )
        : Text(
            refunded || !entryAwaited(p) ? '—' : (compact ? 'Pending' : entryPending),
            style: (compact ? t.labelLarge : t.titleSmall)?.copyWith(color: c.inkMuted, fontStyle: FontStyle.italic),
            maxLines: 2,
          );
    final spoken = [
      raffleSemantics(p),
      if (!compact && ref != null) raffleNumberNote(p),
      if (!compact || won) status,
    ].join('. ');
    return Container(
      padding: EdgeInsets.fromLTRB(compact ? Space.sm : Space.md, Space.sm, Space.xs, Space.sm),
      decoration: BoxDecoration(
        color: won ? c.gold.withValues(alpha: 0.16) : c.surfaceMuted,
        borderRadius: BorderRadius.circular(Radii.md),
        border: Border.all(color: won ? c.gold : c.border),
      ),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Expanded(
            child: Semantics(
              container: true,
              label: spoken,
              excludeSemantics: true,
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    // which draw, and which day or period: 000001 starts again in every draw (owner, 2026-12-18)
                    '${compact ? drawTypeShort(p.type).toUpperCase() : raffleLabel(p.type)} · ${drawPeriodShort(p).toUpperCase()}',
                    style: t.labelSmall?.copyWith(color: c.primary, letterSpacing: 1.2, fontWeight: FontWeight.w800),
                    // never cut: which draw a number belongs to matters as much as the number (it wraps instead)
                  ),
                  const SizedBox(height: Space.xxs),
                  number,
                  if (!compact) ...[
                    if (ref != null || (!refunded && entryAwaited(p))) ...[
                      const SizedBox(height: Space.xxs),
                      Text(
                        ref != null ? raffleNumberNote(p) : entryPendingNote,
                        style: t.bodySmall?.copyWith(color: c.inkMuted),
                      ),
                    ],
                    const SizedBox(height: Space.xs),
                    Row(
                      children: [
                        Icon(icon, size: 14, color: won ? c.goldText : toneColor),
                        const SizedBox(width: Space.xs),
                        Flexible(
                          child: Text(
                            status,
                            style: t.labelSmall?.copyWith(
                              color: won ? c.goldText : toneColor,
                              fontWeight: FontWeight.w600,
                            ),
                          ),
                        ),
                      ],
                    ),
                  ] else if (won)
                    Row(
                      children: [
                        Icon(Icons.emoji_events_rounded, size: 12, color: c.goldText),
                        const SizedBox(width: Space.xxs),
                        Flexible(
                          child: Text(
                            'Won',
                            style: t.labelSmall?.copyWith(color: c.goldText, fontWeight: FontWeight.w700),
                          ),
                        ),
                      ],
                    ),
                ],
              ),
            ),
          ),
          if (!compact && ref != null)
            _CopyButton(
              text: ref,
              tooltip: 'Copy ${drawTypeShort(p.type).toLowerCase()} raffle number',
              done: '${drawTypeShort(p.type)} raffle number $ref copied',
            ),
        ],
      ),
    );
  }
}

class _CopyButton extends StatelessWidget {
  const _CopyButton({required this.text, required this.tooltip, required this.done});

  final String text;
  final String tooltip;
  final String done;

  @override
  Widget build(BuildContext context) => IconButton(
    tooltip: tooltip,
    constraints: const BoxConstraints(minWidth: Breakpoints.minTouch, minHeight: Breakpoints.minTouch),
    icon: Icon(Icons.copy_rounded, size: 18, color: context.colors.inkMuted),
    onPressed: () async {
      await Clipboard.setData(ClipboardData(text: text));
      if (!context.mounted) return;
      ScaffoldMessenger.maybeOf(context)?.showSnackBar(SnackBar(content: Text(done)));
    },
  );
}

/// The ticket's permanent number: whole, copyable, and said not to be a draw number.
class _UniqueNumber extends StatelessWidget {
  const _UniqueNumber({required this.number, required this.label});

  final String number;
  final TextStyle? label;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Semantics(header: true, child: Text('UNIQUE TICKET NUMBER', style: label)),
        Row(
          children: [
            Expanded(child: UniqueTicketNumberText(number: number)),
            _CopyButton(text: number, tooltip: 'Copy unique ticket number', done: 'Copied $number'),
          ],
        ),
        Text(
          'Your permanent ticket reference. Use it when looking up or verifying this ticket. It is not used as a draw '
          'number.',
          style: t.bodySmall?.copyWith(color: c.inkMuted),
        ),
      ],
    );
  }
}

/// A Unique Ticket Number, whole, in even-width characters; read out character by character.
class UniqueTicketNumberText extends StatelessWidget {
  const UniqueTicketNumberText({super.key, required this.number, this.style});

  final String number;
  final TextStyle? style;

  @override
  Widget build(BuildContext context) {
    final t = Theme.of(context).textTheme;
    final spoken = number.replaceAll('-', ' ').split('').join(' ');
    return Semantics(
      label: 'Unique ticket number $spoken',
      excludeSemantics: true,
      child: FittedBox(
        // never cut: a narrow screen or a large text size shrinks the number instead
        fit: BoxFit.scaleDown,
        alignment: Alignment.centerLeft,
        child: Text(
          number,
          maxLines: 1,
          softWrap: false,
          style: (style ?? t.titleLarge)?.copyWith(
            // the bundled sans with even-width figures: Crockford numbers have no I, L, O or U to confuse
            fontFamily: AppType.body,
            fontFeatures: const [FontFeature.tabularFigures()],
            letterSpacing: 1.5,
            fontWeight: FontWeight.w600,
          ),
        ),
      ),
    );
  }
}

/// A list item's foot: the Unique Ticket Number, when it was bought, and the way into the full ticket.
class _CompactFooter extends StatelessWidget {
  const _CompactFooter({required this.ticket, required this.label, required this.opens});

  final Ticket ticket;
  final TextStyle? label;
  final bool opens;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme;
    return Wrap(
      alignment: WrapAlignment.spaceBetween,
      crossAxisAlignment: WrapCrossAlignment.end,
      spacing: Space.md,
      runSpacing: Space.xs,
      children: [
        Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            ExcludeSemantics(child: Text('UNIQUE TICKET NUMBER', style: label)),
            UniqueTicketNumberText(number: ticket.number, style: t.titleSmall),
            Semantics(
              label: 'Purchased ${formatEatLongDate(ticket.purchasedAt)}, ${formatEatClock(ticket.purchasedAt)}',
              excludeSemantics: true,
              child: Text(
                '${formatEatStamp(ticket.purchasedAt)} · ${formatKes(ticket.priceKes)}',
                style: t.bodySmall?.copyWith(color: c.inkMuted),
              ),
            ),
          ],
        ),
        if (opens)
          ExcludeSemantics(
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Text('View ticket', style: t.labelLarge?.copyWith(color: c.primary)),
                Icon(Icons.chevron_right_rounded, size: 20, color: c.primary),
              ],
            ),
          ),
      ],
    );
  }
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
      runSpacing: Space.md,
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

/// What the ticket gave each of the four jackpots: small, on a neutral panel, below everything that identifies it.
class _Contributions extends StatelessWidget {
  const _Contributions({required this.contributions, required this.label});

  final JackpotContributions contributions;
  final TextStyle? label;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: Space.md, vertical: Space.sm),
      decoration: BoxDecoration(color: c.surfaceMuted, borderRadius: BorderRadius.circular(Radii.md)),
      child: Semantics(
        container: true,
        label: 'What this ticket added to each jackpot',
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            ExcludeSemantics(child: Text('THIS TICKET CONTRIBUTES TO THE JACKPOTS', style: label)),
            const SizedBox(height: Space.xs),
            Wrap(
              spacing: Space.lg,
              runSpacing: Space.xxs,
              children: [
                for (final type in DrawType.values)
                  Text(
                    '${drawTypeShort(type)}: +${formatKes(contributions.of(type))}',
                    style: t.bodySmall?.copyWith(
                      fontFeatures: const [FontFeature.tabularFigures()],
                      fontWeight: FontWeight.w600,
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
