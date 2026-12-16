import 'package:flutter/material.dart';
import 'package:go_router/go_router.dart';

import '../../../../app/theme/tokens.dart';
import '../../../../core/formatting/dates.dart';
import '../../../../core/formatting/money.dart';
import '../../../draws/domain/draw_models.dart';
import '../../domain/ticket_models.dart';
import '../ticket_copy.dart';
import 'ticket_stub.dart';

/// The tickets a purchase issued, the same whether they were paid from the wallet or by M-Pesa. One ticket shows as
/// the full raffle ticket; several show a summary (how many, what was paid, when, and the entries in each draw) above
/// each ticket in short, each opening the full ticket. Everything comes from the server's answer.
class PurchasedTickets extends StatelessWidget {
  const PurchasedTickets({super.key, required this.tickets, required this.entries, required this.paidKes});

  final List<Ticket> tickets;
  final EntryCounts entries;

  /// What the purchase cost (from the server: the tickets' price, not an M-Pesa amount that also topped up).
  final int paidKes;

  @override
  Widget build(BuildContext context) {
    if (tickets.isEmpty) return const SizedBox.shrink();
    if (tickets.length == 1) {
      final ticket = tickets.single;
      return TicketStub(ticket: ticket, onTap: () => context.go('/tickets/${ticket.id}'));
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        PurchaseSummary(
          count: tickets.length,
          paidKes: paidKes,
          purchasedAt: tickets.first.purchasedAt,
          entries: entries,
        ),
        const SizedBox(height: Space.md),
        for (final ticket in tickets) ...[
          TicketStub(ticket: ticket, compact: true, onTap: () => context.go('/tickets/${ticket.id}')),
          const SizedBox(height: Space.sm),
        ],
      ],
    );
  }
}

/// A purchase of several tickets at a glance: how many, what was paid and when, and how many entries they hold in
/// each of the four draws (counted from the tickets' own draws). It promises no win.
class PurchaseSummary extends StatelessWidget {
  const PurchaseSummary({
    super.key,
    required this.count,
    required this.paidKes,
    required this.purchasedAt,
    required this.entries,
  });

  final int count;
  final int paidKes;
  final DateTime purchasedAt;
  final EntryCounts entries;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme;
    final label = t.labelSmall?.copyWith(color: c.inkMuted, letterSpacing: 1.4, fontWeight: FontWeight.w600);
    return Container(
      padding: const EdgeInsets.all(Space.lg),
      decoration: BoxDecoration(
        color: c.surfaceMuted,
        borderRadius: BorderRadius.circular(Radii.lg),
        border: Border.all(color: c.border),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text('$count tickets purchased', style: t.titleMedium?.copyWith(fontWeight: FontWeight.w700)),
          Text('Paid ${formatKes(paidKes)}', style: t.bodyMedium),
          Text('${formatEatLongDate(purchasedAt)} · ${formatEatClock(purchasedAt)}', style: t.bodySmall),
          const SizedBox(height: Space.md),
          ExcludeSemantics(child: Text('RAFFLE ENTRIES', style: label)),
          const SizedBox(height: Space.xs),
          for (final type in DrawType.values)
            MergeSemantics(
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: Space.xxs),
                child: Row(
                  children: [
                    Expanded(child: Text('${drawTypeShort(type)} raffle', style: t.bodyMedium)),
                    Text(
                      entries.of(type) == 1 ? '1 entry' : '${entries.of(type)} entries',
                      style: t.bodyMedium?.copyWith(
                        fontWeight: FontWeight.w600,
                        fontFeatures: const [FontFeature.tabularFigures()],
                      ),
                    ),
                  ],
                ),
              ),
            ),
          Divider(color: c.border, height: Space.lg),
          MergeSemantics(
            child: Row(
              children: [
                Expanded(child: Text('Total draw participations', style: t.bodyMedium)),
                Text(
                  '${entries.total}',
                  style: t.titleSmall?.copyWith(
                    fontWeight: FontWeight.w700,
                    fontFeatures: const [FontFeature.tabularFigures()],
                  ),
                ),
              ],
            ),
          ),
          const SizedBox(height: Space.sm),
          Text(
            'Each ticket below has its own four raffle numbers, one for each draw. More tickets mean more entries, not a '
            'guaranteed prize.',
            style: t.bodySmall?.copyWith(color: c.inkMuted),
          ),
        ],
      ),
    );
  }
}
