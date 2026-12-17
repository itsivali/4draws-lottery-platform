import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../app/providers.dart';
import '../../../app/theme/tokens.dart';
import '../../../core/api/api_failure.dart';
import '../../../core/api/idempotency.dart';
import '../../../core/auth/session_manager.dart';
import '../../../core/formatting/dates.dart';
import '../../../core/formatting/money.dart';
import '../../../core/widgets/app_card.dart';
import '../../../core/widgets/async_view.dart';
import '../../../core/widgets/confirm_sheet.dart';
import '../../../core/widgets/content_frame.dart';
import '../../../core/widgets/failure_text.dart';
import '../../../core/widgets/inline_banner.dart';
import '../../../core/widgets/list_row.dart';
import '../../../core/widgets/status_pill.dart';
import '../application/account_providers.dart';
import '../domain/account_models.dart';

/// Deposit, spending and loss limits, reminders, breaks and self-exclusion. Every control shows the server's state and says so when an action
/// fails; nothing here tries to talk the player out of a limit or a break.
class ResponsibleGamingScreen extends ConsumerStatefulWidget {
  const ResponsibleGamingScreen({super.key});

  @override
  ConsumerState<ResponsibleGamingScreen> createState() => _ResponsibleGamingScreenState();
}

class _ResponsibleGamingScreenState extends ConsumerState<ResponsibleGamingScreen> {
  String? _busy;

  Future<void> _run(
    String what,
    Future<void> Function(String key) action, {
    required String done,
    Future<void> Function()? after,
  }) async {
    setState(() => _busy = what);
    final key = newIdempotencyKey();
    try {
      try {
        await action(key);
      } on ApiFailure catch (f) {
        if (!f.outcomeUncertain) rethrow;
        await action(key); // a lost answer: the same key is replayed, never applied twice
      }
      if (after != null) {
        await after();
        return;
      }
      ref
        ..invalidate(accountProvider)
        ..invalidate(limitsProvider);
      if (mounted) ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(done)));
    } on ApiFailure catch (f) {
      if (mounted) {
        final d = describeFailure(f);
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text(
              f.outcomeUncertain
                  ? 'Not confirmed: ${d.title}. Pull down to see whether it was saved.'
                  : 'Not saved: ${d.title}',
            ),
          ),
        );
      }
    } finally {
      if (mounted) setState(() => _busy = null);
    }
  }

  Future<void> _editLimit(String period, LimitState state, LimitKind kind) async {
    final amount = await showDialog<int>(
      context: context,
      builder: (ctx) => _LimitDialog(period: _periodLabel(period), initial: state.current?.amountKes, kind: kind),
    );
    if (amount == null) return;
    await _run(
      '${kind.wire}-$period',
      (key) => ref
          .read(accountRepositoryProvider)
          .setLimit(period: period, amountKes: amount, idempotencyKey: key, kind: kind),
      done: 'Limit saved',
    );
  }

  Future<void> _remindEvery(int minutes) => _run(
    'reminder',
    (key) => ref.read(accountRepositoryProvider).setRealityCheck(minutes: minutes, idempotencyKey: key),
    done: 'Reminder saved',
    after: () async {
      ref.invalidate(realityCheckProvider);
      if (mounted) {
        final done = minutes == 0 ? 'Reminders turned off' : 'Reminder saved';
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(done)));
      }
    },
  );

  static String _kindName(LimitKind k) => switch (k) {
    LimitKind.deposit => 'deposit',
    LimitKind.spend => 'spending',
    LimitKind.loss => 'loss',
  };

  Future<void> _timeout(String duration, String label) async {
    final ok = await confirmAction(
      context,
      title: 'Take a $label break?',
      facts: [('Break', label), ('During the break', 'No ticket purchases or top-ups. You can still withdraw.')],
      note: 'A break cannot be ended early.',
      confirmLabel: 'Start my $label break',
    );
    if (!ok) return;
    await _run(
      'timeout',
      (key) => ref.read(accountRepositoryProvider).startTimeout(duration: duration, idempotencyKey: key),
      done: 'Your break has started',
    );
  }

  Future<void> _exclude(String term, String label) async {
    final ok = await confirmAction(
      context,
      title: 'Self-exclude ${term == 'permanent' ? 'permanently' : 'for $label'}?',
      facts: [
        ('Self-exclusion', label),
        ('While excluded', 'No ticket purchases or top-ups. You can still withdraw your balance.'),
        ('Signed out', 'On every device, straight away.'),
      ],
      note: 'Self-exclusion cannot be shortened or cancelled.',
      confirmLabel: 'Self-exclude',
      destructive: true,
    );
    if (!ok) return;
    await _run(
      'exclude',
      (key) => ref.read(accountRepositoryProvider).selfExclude(term: term, idempotencyKey: key),
      done: 'Self-exclusion has started',
      // the server ended every session (ADR 0030); the sign-in screen says why
      after: () => ref.read(sessionManagerProvider).endedByServer(SessionEndReason.selfExcluded),
    );
  }

  Future<void> _playTime(int minutes) => _run(
    'session',
    (key) => ref.read(accountRepositoryProvider).setSessionLimit(minutes: minutes, idempotencyKey: key),
    done: 'Play-time limit saved',
  );

  /// The daily play-time limits a player may choose, in minutes.
  static const _playTimeChoices = [30, 60, 120, 240, 480];

  static String _every(int minutes) => switch (minutes) {
    0 => 'Off',
    60 => '1 hour',
    _ when minutes % 60 == 0 => '${minutes ~/ 60} hours',
    _ => '$minutes minutes',
  };

  static String _periodLabel(String p) => switch (p) {
    'daily' => 'Daily',
    'weekly' => 'Weekly',
    'monthly' => 'Monthly',
    _ => p,
  };

  @override
  Widget build(BuildContext context) {
    final account = ref.watch(accountProvider);
    final limits = ref.watch(limitsProvider);
    final reminder = ref.watch(realityCheckProvider);
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    final restricted = account.value?.restriction;
    return PageScaffold(
      title: 'Play safely',
      onRefresh: () async {
        ref
          ..invalidate(accountProvider)
          ..invalidate(limitsProvider)
          ..invalidate(realityCheckProvider);
      },
      children: [
        if (restricted != null)
          InlineBanner(
            tone: StatusTone.pending,
            title: restricted.selfExclusion ? 'Self-excluded' : 'On a break',
            message: restricted.until == null
                ? 'Permanently. Ticket purchases and top-ups are closed.'
                : 'Until ${formatEat(restricted.until!)}. Ticket purchases and top-ups are closed until then.',
          ),
        for (final (kind, title, note) in const [
          (LimitKind.deposit, 'Deposit limits', 'The most you can put into your wallet in a day, a week or a month.'),
          (LimitKind.spend, 'Spending limits', 'The most you can spend on tickets in a day, a week or a month.'),
          (
            LimitKind.loss,
            'Loss limits',
            'The most you can lose in a day, a week or a month: what you spend on tickets less the prizes you win.',
          ),
        ])
          AppCard(
            title: title,
            padding: const EdgeInsets.only(top: Space.lg),
            child: AsyncView(
              value: limits,
              what: 'your limits',
              onRetry: () => ref.invalidate(limitsProvider),
              data: (sets) {
                final map = sets.of(kind);
                final tag = kind.wire;
                return Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Padding(
                      padding: const EdgeInsets.fromLTRB(Space.lg, 0, Space.lg, Space.sm),
                      child: Text(note, style: t.bodySmall?.copyWith(color: c.inkMuted)),
                    ),
                    for (final (i, p) in const ['daily', 'weekly', 'monthly'].indexed) ...[
                      if (i > 0) Divider(indent: Space.lg, endIndent: Space.lg, color: c.border),
                      ListRow(
                        icon: switch (kind) {
                          LimitKind.deposit => Icons.speed_rounded,
                          LimitKind.spend => Icons.confirmation_number_outlined,
                          LimitKind.loss => Icons.trending_down_rounded,
                        },
                        title: _periodLabel(p),
                        subtitle: [
                          map[p]?.current == null ? 'No limit' : formatKes(map[p]!.current!.amountKes),
                          if (map[p]?.pending case final pending?)
                            'rising to ${formatKes(pending.amountKes)} from ${formatEat(pending.effectiveFrom)}',
                        ].join(' · '),
                        trailing: _busy == '$tag-$p'
                            ? const SizedBox.square(dimension: 20, child: CircularProgressIndicator(strokeWidth: 2))
                            : TextButton(
                                onPressed: _busy == null
                                    ? () => _editLimit(p, map[p] ?? const LimitState(), kind)
                                    : null,
                                child: Text(
                                  'Change',
                                  semanticsLabel: 'Change ${_periodLabel(p).toLowerCase()} ${_kindName(kind)} limit',
                                ),
                              ),
                      ),
                    ],
                  ],
                );
              },
            ),
          ),
        AppCard(
          title: 'Daily play time',
          child: AsyncView(
            value: limits,
            what: 'your play time',
            onRetry: () => ref.invalidate(limitsProvider),
            data: (sets) {
              final s = sets.session;
              if (s == null) return const SizedBox.shrink();
              return Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    'The most time you can be active in the app each day. At your limit, ticket purchases and top-ups '
                    'stop until midnight (Nairobi time); you can still withdraw. A lower limit applies at once, a '
                    'higher one after 24 hours.',
                    style: t.bodyMedium?.copyWith(color: c.inkMuted),
                  ),
                  const SizedBox(height: Space.sm),
                  Text(
                    s.minutes == null
                        ? 'Today: ${_every(s.activeMinutesToday)} active · no limit'
                        : 'Today: ${_every(s.activeMinutesToday)} of ${_every(s.minutes!)}${s.reached ? ' · reached' : ''}',
                    style: t.titleSmall,
                  ),
                  if (s.pendingMinutes != null && s.pendingFrom != null)
                    Text(
                      'Rising to ${_every(s.pendingMinutes!)} from ${formatEat(s.pendingFrom!)}',
                      style: t.bodySmall?.copyWith(color: c.inkMuted),
                    ),
                  const SizedBox(height: Space.md),
                  Wrap(
                    spacing: Space.sm,
                    runSpacing: Space.sm,
                    children: [
                      for (final m in _playTimeChoices)
                        ChoiceChip(
                          label: Text(_every(m)),
                          tooltip: 'Limit my play time to ${_every(m)} a day',
                          selected: m == s.minutes,
                          onSelected: _busy == null && m != s.minutes ? (_) => _playTime(m) : null,
                        ),
                    ],
                  ),
                ],
              );
            },
          ),
        ),
        AppCard(
          title: 'Reminders',
          child: AsyncView(
            value: reminder,
            what: 'your reminder',
            onRetry: () => ref.invalidate(realityCheckProvider),
            data: (r) => Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  'While you use the app, it stops you every so often to show how long you have played and what you '
                  'have spent and won. You can space it out or turn it off.',
                  style: t.bodyMedium?.copyWith(color: c.inkMuted),
                ),
                const SizedBox(height: Space.md),
                Wrap(
                  spacing: Space.sm,
                  runSpacing: Space.sm,
                  children: [
                    for (final m in r.choices)
                      ChoiceChip(
                        label: Text(_every(m)),
                        tooltip: m == 0 ? 'Turn reminders off' : 'Remind me every ${_every(m)}',
                        selected: m == r.intervalMinutes,
                        onSelected: _busy == null && m != r.intervalMinutes ? (_) => _remindEvery(m) : null,
                      ),
                  ],
                ),
              ],
            ),
          ),
        ),
        AppCard(
          title: 'Take a break',
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text('Pause ticket purchases and top-ups for a while.', style: t.bodyMedium?.copyWith(color: c.inkMuted)),
              const SizedBox(height: Space.md),
              Wrap(
                spacing: Space.sm,
                runSpacing: Space.sm,
                children: [
                  for (final (d, label) in const [('24h', '24-hour'), ('7d', '7-day'), ('30d', '30-day')])
                    OutlinedButton(onPressed: _busy == null ? () => _timeout(d, label) : null, child: Text(label)),
                ],
              ),
            ],
          ),
        ),
        AppCard(
          title: 'Self-exclusion',
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                'Stop for a long time. It cannot be shortened once started.',
                style: t.bodyMedium?.copyWith(color: c.inkMuted),
              ),
              const SizedBox(height: Space.md),
              Wrap(
                spacing: Space.sm,
                runSpacing: Space.sm,
                children: [
                  for (final (term, label) in const [
                    ('6m', '6 months'),
                    ('1y', '1 year'),
                    ('permanent', 'Permanently'),
                  ])
                    OutlinedButton(onPressed: _busy == null ? () => _exclude(term, label) : null, child: Text(label)),
                ],
              ),
            ],
          ),
        ),
        AppCard(
          title: 'Getting help',
          tinted: true,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                'If gambling stops being fun, take a break with the tools above and talk to someone you trust. '
                'Free, confidential support is available from:',
                style: t.bodyMedium?.copyWith(color: c.onPrimaryContainer),
              ),
              const SizedBox(height: Space.md),
              Text('Responsible Gambling Kenya', style: t.titleMedium?.copyWith(color: c.onPrimaryContainer)),
              SelectableText('responsiblegambling.or.ke', style: t.bodyMedium?.copyWith(color: c.onPrimaryContainer)),
            ],
          ),
        ),
      ],
    );
  }
}

/// Asks for one limit. The controller lives with the dialog, so it outlives the exit animation.
class _LimitDialog extends StatefulWidget {
  const _LimitDialog({required this.period, required this.initial, required this.kind});

  final String period;
  final int? initial;
  final LimitKind kind;

  @override
  State<_LimitDialog> createState() => _LimitDialogState();
}

class _LimitDialogState extends State<_LimitDialog> {
  late final _controller = TextEditingController(text: widget.initial?.toString() ?? '');
  String? _error;

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  void _save() {
    final n = int.tryParse(_controller.text);
    if (n == null || n <= 0) {
      setState(() => _error = 'Enter a whole number of shillings above zero.');
      return;
    }
    Navigator.pop(context, n);
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: Text('${widget.period} ${_ResponsibleGamingScreenState._kindName(widget.kind)} limit'),
    content: Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        TextField(
          controller: _controller,
          autofocus: true,
          keyboardType: TextInputType.number,
          inputFormatters: [FilteringTextInputFormatter.digitsOnly],
          onSubmitted: (_) => _save(),
          decoration: InputDecoration(
            prefixText: 'KES ',
            labelText: switch (widget.kind) {
              LimitKind.deposit => 'Most you can deposit',
              LimitKind.spend => 'Most you can spend on tickets',
              LimitKind.loss => 'Most you can lose',
            },
            errorText: _error,
          ),
        ),
        const SizedBox(height: Space.md),
        Text(
          'Lowering a limit applies now. Raising it applies after a cooling-off period.',
          style: Theme.of(context).textTheme.bodySmall,
        ),
      ],
    ),
    actions: [
      TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
      FilledButton(onPressed: _save, child: const Text('Save')),
    ],
  );
}
