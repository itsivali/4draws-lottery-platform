import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../app/theme/tokens.dart';
import '../../../core/formatting/dates.dart';
import '../../../core/formatting/money.dart';
import '../../../core/widgets/async_view.dart';
import '../../../core/widgets/content_frame.dart';
import '../../../core/widgets/hero_card.dart';
import '../../../core/widgets/inline_banner.dart';
import '../../../core/widgets/status_pill.dart';
import '../application/tickets_providers.dart';
import '../domain/ticket_models.dart';
import 'ticket_copy.dart';
import 'widgets/ticket_stub.dart';

/// Which tickets the list shows.
enum TicketFilter { all, inPlay, won, finished }

/// Every ticket the player bought, newest first, a page at a time: a summary of what is still in play and what was
/// won, a filter, and the tickets grouped by the day they were bought, each with its four draws.
class MyTicketsScreen extends ConsumerStatefulWidget {
  const MyTicketsScreen({super.key});

  @override
  ConsumerState<MyTicketsScreen> createState() => _MyTicketsScreenState();
}

class _MyTicketsScreenState extends ConsumerState<MyTicketsScreen> {
  final List<Ticket> _more = [];
  String? _next;
  bool _loading = false;
  Object? _error;
  bool _started = false;
  TicketFilter _filter = TicketFilter.all;

  Future<void> _loadMore() async {
    if (_loading || _next == null) return;
    setState(() => _loading = true);
    try {
      final page = await ref.read(ticketsRepositoryProvider).mine(before: _next);
      if (!mounted) return;
      setState(() {
        _more.addAll(page.tickets);
        _next = page.nextBefore;
        _error = null;
      });
    } on Object catch (e) {
      if (mounted) setState(() => _error = e);
    } finally {
      if (mounted) setState(() => _loading = false);
    }
  }

  bool _keep(Ticket t) => switch (_filter) {
    TicketFilter.all => true,
    TicketFilter.inPlay => stillInPlay(t),
    TicketFilter.won => t.wonKes > 0 && !t.refunded,
    TicketFilter.finished => !stillInPlay(t),
  };

  @override
  Widget build(BuildContext context) {
    final first = ref.watch(myTicketsProvider);
    if (first.hasValue && !_started) {
      _started = true;
      _next = first.requireValue.nextBefore;
    }
    final t = Theme.of(context).textTheme;
    return Scaffold(
      appBar: AppBar(
        title: Semantics(header: true, child: const Text('My tickets')),
        actions: [TextButton(onPressed: () => context.go('/tickets'), child: const Text('Buy'))],
      ),
      body: SafeArea(
        top: false,
        child: RefreshIndicator(
          onRefresh: () async {
            setState(() {
              _more.clear();
              _started = false;
            });
            ref.invalidate(myTicketsProvider);
          },
          child: ListView(
            padding: const EdgeInsets.fromLTRB(Space.lg, Space.lg, Space.lg, Space.xxl),
            children: [
              ContentFrame(
                child: AsyncView(
                  value: first,
                  what: 'your tickets',
                  onRetry: () => ref.invalidate(myTicketsProvider),
                  data: (page) {
                    final all = [...page.tickets, ..._more];
                    if (all.isEmpty) {
                      return InlineBanner(
                        tone: StatusTone.neutral,
                        icon: Icons.confirmation_number_outlined,
                        title: 'No tickets yet',
                        message:
                            'Each ticket you buy shows here with its number and the four draws it is in: '
                            "today's, this week's, this month's and this quarter's.",
                        actionLabel: 'Buy tickets',
                        onAction: () => context.go('/tickets'),
                      );
                    }
                    final shown = all.where(_keep).toList();
                    // newest first, under the day they were bought (Nairobi)
                    final days = <String, List<Ticket>>{};
                    for (final ticket in shown) {
                      days.putIfAbsent(formatDay(ticket.purchaseDate), () => []).add(ticket);
                    }
                    return Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        _Summary(tickets: all, more: _next != null),
                        const SizedBox(height: Space.lg),
                        _Filters(value: _filter, onChanged: (f) => setState(() => _filter = f)),
                        const SizedBox(height: Space.lg),
                        if (shown.isEmpty)
                          Padding(
                            padding: const EdgeInsets.symmetric(vertical: Space.lg),
                            child: Text(
                              switch (_filter) {
                                TicketFilter.inPlay => 'None of these tickets is still waiting for a draw.',
                                TicketFilter.won => 'None of these tickets has won yet.',
                                TicketFilter.finished => 'Every one of these tickets is still in a draw.',
                                TicketFilter.all => '',
                              },
                              style: t.bodyMedium,
                              textAlign: TextAlign.center,
                            ),
                          ),
                        for (final MapEntry(key: day, value: list) in days.entries) ...[
                          Padding(
                            padding: const EdgeInsets.only(bottom: Space.sm, top: Space.xs),
                            child: Semantics(
                              header: true,
                              child: Text(
                                '$day · ${list.length == 1 ? '1 ticket' : '${list.length} tickets'}',
                                style: t.titleSmall,
                              ),
                            ),
                          ),
                          for (final ticket in list) ...[
                            TicketStub(ticket: ticket, compact: true, onTap: () => context.go('/tickets/${ticket.id}')),
                            const SizedBox(height: Space.md),
                          ],
                        ],
                        if (_error != null)
                          InlineBanner(
                            tone: StatusTone.error,
                            title: "Couldn't load more tickets",
                            actionLabel: 'Try again',
                            onAction: _loadMore,
                          ),
                        if (_next != null)
                          TextButton(
                            onPressed: _loading ? null : _loadMore,
                            child: Text(_loading ? 'Loading…' : 'Show older tickets'),
                          ),
                      ],
                    );
                  },
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// How many tickets, how many still in a draw, and what they have won.
class _Summary extends StatelessWidget {
  const _Summary({required this.tickets, required this.more});

  final List<Ticket> tickets;

  /// Older tickets are not loaded yet: the figures are for those shown.
  final bool more;

  @override
  Widget build(BuildContext context) {
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    final inPlay = tickets.where(stillInPlay).length;
    final won = tickets.where((x) => !x.refunded).fold(0, (a, x) => a + x.wonKes);
    Widget figure(String value, String label) => Expanded(
      child: MergeSemantics(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              value,
              style: t.headlineSmall?.copyWith(color: c.onHero, fontWeight: FontWeight.w700),
            ),
            Text(label, style: t.bodySmall?.copyWith(color: c.onHeroMuted)),
          ],
        ),
      ),
    );
    return HeroCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              figure('${tickets.length}${more ? '+' : ''}', tickets.length == 1 ? 'ticket' : 'tickets'),
              figure('$inPlay', 'still in a draw'),
              figure(formatKes(won), 'won so far'),
            ],
          ),
          const SizedBox(height: Space.md),
          Text(
            "Every ticket is in four draws: the day's, the week's, the month's and the quarter's it was bought in. "
            'Winning one does not take it out of the others.',
            style: t.bodySmall?.copyWith(color: c.onHeroMuted),
          ),
        ],
      ),
    );
  }
}

class _Filters extends StatelessWidget {
  const _Filters({required this.value, required this.onChanged});

  final TicketFilter value;
  final ValueChanged<TicketFilter> onChanged;

  @override
  Widget build(BuildContext context) => SingleChildScrollView(
    scrollDirection: Axis.horizontal,
    child: Row(
      children: [
        for (final (f, label) in const [
          (TicketFilter.all, 'All'),
          (TicketFilter.inPlay, 'In play'),
          (TicketFilter.won, 'Won'),
          (TicketFilter.finished, 'All drawn'),
        ])
          Padding(
            padding: const EdgeInsets.only(right: Space.sm),
            child: ChoiceChip(label: Text(label), selected: value == f, onSelected: (_) => onChanged(f)),
          ),
      ],
    ),
  );
}
