import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../app/theme/tokens.dart';
import '../../../core/api/api_failure.dart';
import '../../../core/api/idempotency.dart';
import '../../../core/formatting/dates.dart';
import '../../../core/widgets/app_card.dart';
import '../../../core/widgets/async_view.dart';
import '../../../core/widgets/content_frame.dart';
import '../../../core/widgets/failure_text.dart';
import '../../../core/widgets/list_row.dart';
import '../application/notices_providers.dart';
import '../domain/notice_models.dart';

IconData _icon(String kind) => switch (kind) {
  'tickets' => Icons.confirmation_number_outlined,
  'draw_day' => Icons.campaign_outlined,
  'results' => Icons.emoji_events_outlined,
  _ => Icons.notifications_none_rounded,
};

/// The bell in the top bar: opens the notices, with the number unread on it.
class NoticeBell extends ConsumerWidget {
  const NoticeBell({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final unread = ref.watch(unreadNoticesProvider).value ?? 0;
    final label = unread == 0 ? 'Notifications' : 'Notifications, $unread unread';
    return IconButton(
      tooltip: label,
      onPressed: () => context.push('/home/notices'),
      icon: Badge(
        isLabelVisible: unread > 0,
        label: Text(unread > 99 ? '99+' : '$unread'),
        child: Icon(unread > 0 ? Icons.notifications_rounded : Icons.notifications_none_rounded, semanticLabel: label),
      ),
    );
  }
}

/// The player's notices (ADR 0066): their raffle numbers, draws about to start and results. Opening the list marks
/// them read.
class NoticesScreen extends ConsumerStatefulWidget {
  const NoticesScreen({super.key});

  @override
  ConsumerState<NoticesScreen> createState() => _NoticesScreenState();
}

class _NoticesScreenState extends ConsumerState<NoticesScreen> {
  bool _marked = false;

  Future<void> _markRead(NoticePage page) async {
    if (_marked || page.unread == 0) return;
    _marked = true;
    try {
      await ref.read(noticesRepositoryProvider).markAllRead(idempotencyKey: newIdempotencyKey());
      ref.invalidate(unreadNoticesProvider);
    } on Object {
      _marked = false; // tried again on the next visit; the list still shows
    }
  }

  @override
  Widget build(BuildContext context) {
    final page = ref.watch(noticesProvider);
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    if (page.value case final p?) WidgetsBinding.instance.addPostFrameCallback((_) => _markRead(p));
    return PageScaffold(
      title: 'Notifications',
      actions: [
        IconButton(
          tooltip: 'Notification settings',
          onPressed: () => context.push('/account/notifications'),
          icon: const Icon(Icons.tune_rounded),
        ),
      ],
      onRefresh: () async {
        _marked = false;
        ref.invalidate(noticesProvider);
        await ref.read(noticesProvider.future);
      },
      children: [
        AsyncView(
          value: page,
          what: 'your notifications',
          onRetry: () => ref.invalidate(noticesProvider),
          data: (p) => p.notices.isEmpty
              ? AppCard(
                  child: Text(
                    'Nothing yet. When you buy tickets, your raffle numbers appear here, and so do the draws you are in '
                    'and their results.',
                    style: t.bodyMedium?.copyWith(color: c.inkMuted),
                  ),
                )
              : Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    for (final n in p.notices) ...[_NoticeCard(notice: n), const SizedBox(height: Space.md)],
                  ],
                ),
        ),
      ],
    );
  }
}

class _NoticeCard extends StatelessWidget {
  const _NoticeCard({required this.notice});

  final Notice notice;

  @override
  Widget build(BuildContext context) {
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    return AppCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Icon(_icon(notice.kind), color: c.primary),
              const SizedBox(width: Space.md),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      notice.title,
                      style: t.titleSmall?.copyWith(fontWeight: notice.read ? FontWeight.w500 : FontWeight.w700),
                    ),
                    const SizedBox(height: Space.xxs),
                    Text(formatEat(notice.createdAt), style: t.bodySmall?.copyWith(color: c.inkMuted)),
                  ],
                ),
              ),
              if (!notice.read)
                Semantics(
                  label: 'Unread',
                  child: Container(
                    width: 10,
                    height: 10,
                    margin: const EdgeInsets.only(top: Space.xs),
                    decoration: BoxDecoration(color: c.primary, shape: BoxShape.circle),
                  ),
                ),
            ],
          ),
          const SizedBox(height: Space.sm),
          SelectableText(notice.body, style: t.bodyMedium),
          if (notice.drawId case final id?)
            Align(
              alignment: Alignment.centerLeft,
              child: TextButton(onPressed: () => context.push('/draws/$id'), child: const Text('See the draw')),
            )
          else if (notice.kind == 'tickets')
            Align(
              alignment: Alignment.centerLeft,
              child: TextButton(onPressed: () => context.go('/tickets/mine'), child: const Text('See my tickets')),
            ),
        ],
      ),
    );
  }
}

/// Which notifications the player gets: each kind can be switched off (ADR 0066).
class NotificationSettingsScreen extends ConsumerStatefulWidget {
  const NotificationSettingsScreen({super.key});

  @override
  ConsumerState<NotificationSettingsScreen> createState() => _NotificationSettingsScreenState();
}

class _NotificationSettingsScreenState extends ConsumerState<NotificationSettingsScreen> {
  String? _busy;
  String? _error;

  Future<void> _set(String kind, bool on) async {
    setState(() {
      _busy = kind;
      _error = null;
    });
    try {
      await ref.read(noticesRepositoryProvider).setPreference(kind, on, idempotencyKey: newIdempotencyKey());
      ref.invalidate(noticePreferencesProvider);
      await ref.read(noticePreferencesProvider.future);
    } on ApiFailure catch (f) {
      setState(() => _error = 'Not saved: ${describeFailure(f).title}');
    } finally {
      if (mounted) setState(() => _busy = null);
    }
  }

  @override
  Widget build(BuildContext context) {
    final prefs = ref.watch(noticePreferencesProvider);
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    return PageScaffold(
      title: 'Notifications',
      children: [
        Text(
          'Notifications appear under the bell on the Home screen. They are about tickets you have bought; '
          'they never ask you to buy more.',
          style: t.bodyMedium?.copyWith(color: c.inkMuted),
        ),
        AsyncView(
          value: prefs,
          what: 'your notification settings',
          onRetry: () => ref.invalidate(noticePreferencesProvider),
          data: (p) => RowGroup(
            children: [
              for (final (kind, title, subtitle) in noticeKinds)
                ListRow(
                  icon: _icon(kind),
                  title: title,
                  subtitle: subtitle,
                  trailing: Switch(value: p[kind] ?? true, onChanged: _busy == null ? (v) => _set(kind, v) : null),
                ),
            ],
          ),
        ),
        if (_error case final e?) Text(e, style: t.bodyMedium?.copyWith(color: c.error)),
        Text(
          'While you are on a break or have excluded yourself, you are not reminded about draws. Results of draws '
          'you are in are still shown.',
          style: t.bodySmall?.copyWith(color: c.inkMuted),
        ),
      ],
    );
  }
}
