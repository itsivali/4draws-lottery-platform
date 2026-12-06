import 'package:flutter/material.dart';

import '../../../../app/theme/tokens.dart';
import '../../../../core/formatting/dates.dart';
import '../../../../core/formatting/money.dart';
import '../../../../core/widgets/status_pill.dart';
import '../../domain/ticket_models.dart';
import '../ticket_copy.dart';

/// A ticket as a printed raffle stub: the number large, with even-width figures, read character by character by screen readers;
/// the price, when it was bought and its four draws below a perforation.
class TicketStub extends StatelessWidget {
  const TicketStub({super.key, required this.ticket, this.onTap, this.compact = false});

  final Ticket ticket;
  final VoidCallback? onTap;
  final bool compact;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme;
    final spoken = ticket.number.replaceAll('-', ' ').split('').join(' ');
    final body = Padding(
      padding: const EdgeInsets.all(Space.lg),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              ExcludeSemantics(child: Icon(Icons.confirmation_number_rounded, color: c.primary)),
              const SizedBox(width: Space.sm),
              Text('Ticket', style: t.labelLarge?.copyWith(color: c.inkMuted)),
              const Spacer(),
              if (ticket.refunded)
                const StatusPill(tone: StatusTone.warning, label: 'Refunded', compact: true)
              else if (ticket.wonKes > 0)
                StatusPill(tone: StatusTone.success, label: 'Won ${formatKes(ticket.wonKes)}', compact: true),
            ],
          ),
          const SizedBox(height: Space.sm),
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
          if (!compact) ...[
            const SizedBox(height: Space.md),
            _Perforation(color: c.border),
            const SizedBox(height: Space.md),
            for (final p in ticket.draws)
              Padding(
                padding: const EdgeInsets.only(bottom: Space.xs),
                child: Row(
                  children: [
                    SizedBox(width: 88, child: Text(drawTypeShort(p.type), style: t.bodyMedium)),
                    Expanded(
                      child: Align(
                        alignment: Alignment.centerLeft,
                        child: StatusPill(
                          tone: participationStatus(p).$1,
                          label: participationStatus(p).$2,
                          compact: true,
                        ),
                      ),
                    ),
                  ],
                ),
              ),
          ],
        ],
      ),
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
