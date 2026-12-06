import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../app/theme/tokens.dart';
import '../../../core/formatting/dates.dart';
import '../../../core/widgets/app_card.dart';
import '../../../core/widgets/async_view.dart';
import '../../../core/widgets/content_frame.dart';
import '../../../core/widgets/list_row.dart';
import '../../../core/widgets/status_pill.dart';
import '../../draws/presentation/draw_copy.dart';
import '../application/tickets_providers.dart';
import 'ticket_copy.dart';
import 'widgets/ticket_stub.dart';

/// One ticket: its number, when it was bought, and where it stands in each of its four draws.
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
                    AppCard(
                      title: 'Its draws',
                      icon: Icons.emoji_events_outlined,
                      padding: const EdgeInsets.only(top: Space.lg),
                      child: Column(
                        children: [
                          for (final p in t.draws)
                            ListRow(
                              icon: p.won ? Icons.emoji_events_rounded : Icons.event_rounded,
                              iconColor: p.won ? context.colors.goldText : context.colors.inkMuted,
                              title: '${drawTypeLabel(p.type)} · ${formatPeriod(p.periodStart, p.periodEnd)}',
                              subtitle: participationStatus(p).$2,
                              chevron: p.drawId != null,
                              onTap: p.drawId == null ? null : () => context.go('/draws/${p.drawId}'),
                            ),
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
