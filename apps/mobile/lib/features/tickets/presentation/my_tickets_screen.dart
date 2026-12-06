import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../app/theme/tokens.dart';
import '../../../core/widgets/async_view.dart';
import '../../../core/widgets/content_frame.dart';
import '../../../core/widgets/inline_banner.dart';
import '../../../core/widgets/status_pill.dart';
import '../application/tickets_providers.dart';
import '../domain/ticket_models.dart';
import 'widgets/ticket_stub.dart';

/// Every ticket the player bought, newest first, a page at a time.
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

  @override
  Widget build(BuildContext context) {
    final first = ref.watch(myTicketsProvider);
    if (first.hasValue && !_started) {
      _started = true;
      _next = first.requireValue.nextBefore;
    }
    return Scaffold(
      appBar: AppBar(title: Semantics(header: true, child: const Text('My tickets'))),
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
                        message: 'Tickets you buy show here with their numbers and draws.',
                        actionLabel: 'Buy tickets',
                        onAction: () => context.go('/tickets'),
                      );
                    }
                    return Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        for (final ticket in all) ...[
                          TicketStub(ticket: ticket, compact: true, onTap: () => context.go('/tickets/${ticket.id}')),
                          const SizedBox(height: Space.sm),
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
