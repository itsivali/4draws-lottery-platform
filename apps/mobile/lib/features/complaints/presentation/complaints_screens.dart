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
import '../../../core/widgets/status_pill.dart';
import '../application/complaints_providers.dart';
import '../domain/complaint_models.dart';

(StatusTone, String) _status(ComplaintStatus s) => switch (s) {
  ComplaintStatus.open => (StatusTone.pending, 'Received'),
  ComplaintStatus.acknowledged => (StatusTone.pending, 'Being looked into'),
  ComplaintStatus.awaitingPlayer => (StatusTone.warning, 'Waiting for your answer'),
  ComplaintStatus.resolved => (StatusTone.success, 'Answered'),
  ComplaintStatus.escalated => (StatusTone.neutral, 'Referred to the regulator'),
};

String _category(String c) => complaintCategories.firstWhere((x) => x.$1 == c, orElse: () => (c, c)).$2;

/// The player's complaints (ADR 0050), with a way to make a new one.
class ComplaintsScreen extends ConsumerWidget {
  const ComplaintsScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final list = ref.watch(myComplaintsProvider);
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    return PageScaffold(
      title: 'Complaints',
      onRefresh: () async => ref.invalidate(myComplaintsProvider),
      children: [
        AppCard(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                'Something went wrong with a payment, a ticket, a draw or your account? Tell us. We acknowledge every '
                'complaint within 2 days and answer in writing within 14 days. If you are not satisfied with our answer, '
                'you can take it to the regulator.',
                style: t.bodyMedium?.copyWith(color: c.inkMuted),
              ),
              const SizedBox(height: Space.md),
              FilledButton.icon(
                onPressed: () => context.push('/account/complaints/new'),
                icon: const Icon(Icons.edit_note_rounded),
                label: const Text('Make a complaint'),
              ),
            ],
          ),
        ),
        AppCard(
          title: 'Your complaints',
          padding: const EdgeInsets.only(top: Space.lg),
          child: AsyncView(
            value: list,
            what: 'your complaints',
            onRetry: () => ref.invalidate(myComplaintsProvider),
            data: (items) => items.isEmpty
                ? Padding(
                    padding: const EdgeInsets.fromLTRB(Space.lg, 0, Space.lg, Space.lg),
                    child: Text('You have not made a complaint.', style: t.bodyMedium?.copyWith(color: c.inkMuted)),
                  )
                : Column(
                    children: [
                      for (final x in items)
                        ListRow(
                          icon: Icons.forum_outlined,
                          title: x.subject,
                          subtitle: '${x.reference} · ${_status(x.status).$2}',
                          chevron: true,
                          onTap: () => context.push('/account/complaints/${x.id}'),
                        ),
                    ],
                  ),
          ),
        ),
      ],
    );
  }
}

/// Makes a complaint: what it is about, what happened, and the receipt or ticket it concerns.
class NewComplaintScreen extends ConsumerStatefulWidget {
  const NewComplaintScreen({super.key});

  @override
  ConsumerState<NewComplaintScreen> createState() => _NewComplaintScreenState();
}

class _NewComplaintScreenState extends ConsumerState<NewComplaintScreen> {
  final _form = GlobalKey<FormState>();
  final _subject = TextEditingController();
  final _description = TextEditingController();
  final _related = TextEditingController();
  final _key = newIdempotencyKey(); // a lost answer is replayed, never lodged twice
  String? _category;
  bool _busy = false;
  String? _error;

  @override
  void dispose() {
    _subject.dispose();
    _description.dispose();
    _related.dispose();
    super.dispose();
  }

  Future<void> _send() async {
    if (!(_form.currentState?.validate() ?? false)) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final c = await ref
          .read(complaintsRepositoryProvider)
          .lodge(
            category: _category!,
            subject: _subject.text.trim(),
            description: _description.text.trim(),
            related: _related.text.trim(),
            idempotencyKey: _key,
          );
      ref.invalidate(myComplaintsProvider);
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('Complaint ${c.reference} sent')));
      context.pushReplacement('/account/complaints/${c.id}');
    } on ApiFailure catch (f) {
      setState(() => _error = describeFailure(f).title);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = Theme.of(context).textTheme;
    return PageScaffold(
      title: 'Make a complaint',
      children: [
        AppCard(
          child: Form(
            key: _form,
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                DropdownButtonFormField<String>(
                  initialValue: _category,
                  decoration: const InputDecoration(labelText: 'What is it about?'),
                  items: [for (final (v, label) in complaintCategories) DropdownMenuItem(value: v, child: Text(label))],
                  onChanged: _busy ? null : (v) => setState(() => _category = v),
                  validator: (v) => v == null ? 'Choose what it is about' : null,
                ),
                const SizedBox(height: Space.md),
                TextFormField(
                  controller: _subject,
                  maxLength: 200,
                  decoration: const InputDecoration(labelText: 'In a few words'),
                  validator: (v) => (v ?? '').trim().isEmpty ? 'Say what the complaint is about' : null,
                ),
                TextFormField(
                  controller: _description,
                  maxLength: 4000,
                  minLines: 4,
                  maxLines: 10,
                  decoration: const InputDecoration(labelText: 'What happened', alignLabelWithHint: true),
                  validator: (v) => (v ?? '').trim().isEmpty ? 'Tell us what happened' : null,
                ),
                TextFormField(
                  controller: _related,
                  maxLength: 200,
                  decoration: const InputDecoration(
                    labelText: 'M-Pesa receipt, ticket number or draw (optional)',
                    helperText: 'For a payment, the code from your M-Pesa message helps us find it fast.',
                  ),
                ),
                if (_error != null) ...[
                  const SizedBox(height: Space.sm),
                  Text(_error!, style: t.bodyMedium?.copyWith(color: context.colors.error)),
                ],
                const SizedBox(height: Space.md),
                FilledButton(onPressed: _busy ? null : _send, child: Text(_busy ? 'Sending…' : 'Send complaint')),
              ],
            ),
          ),
        ),
      ],
    );
  }
}

/// One complaint: where it stands, what was said, and a way to answer while it is open.
class ComplaintScreen extends ConsumerStatefulWidget {
  const ComplaintScreen({super.key, required this.id});

  final String id;

  @override
  ConsumerState<ComplaintScreen> createState() => _ComplaintScreenState();
}

class _ComplaintScreenState extends ConsumerState<ComplaintScreen> {
  final _reply = TextEditingController();
  bool _busy = false;

  @override
  void dispose() {
    _reply.dispose();
    super.dispose();
  }

  Future<void> _send() async {
    final body = _reply.text.trim();
    if (body.isEmpty) return;
    setState(() => _busy = true);
    try {
      await ref.read(complaintsRepositoryProvider).message(widget.id, body, idempotencyKey: newIdempotencyKey());
      _reply.clear();
      ref
        ..invalidate(complaintProvider(widget.id))
        ..invalidate(myComplaintsProvider);
    } on ApiFailure catch (f) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('Not sent: ${describeFailure(f).title}')));
      }
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final value = ref.watch(complaintProvider(widget.id));
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    return PageScaffold(
      title: 'Complaint',
      onRefresh: () async => ref.invalidate(complaintProvider(widget.id)),
      children: [
        AsyncView(
          value: value,
          what: 'the complaint',
          onRetry: () => ref.invalidate(complaintProvider(widget.id)),
          data: (x) {
            final (tone, label) = _status(x.status);
            return Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                AppCard(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(x.subject, style: t.titleMedium),
                      const SizedBox(height: Space.xs),
                      Text(
                        '${x.reference} · ${_category(x.category)}',
                        style: t.bodySmall?.copyWith(color: c.inkMuted),
                      ),
                      const SizedBox(height: Space.sm),
                      StatusPill(tone: tone, label: label),
                      if (!x.status.closed) ...[
                        const SizedBox(height: Space.sm),
                        Text(
                          'We will answer by ${formatEat(x.answerBy)}.',
                          style: t.bodySmall?.copyWith(color: c.inkMuted),
                        ),
                      ],
                      if (x.outcome.isNotEmpty) ...[
                        const SizedBox(height: Space.md),
                        Text(
                          x.status == ComplaintStatus.escalated
                              ? 'Referred to the regulator'
                              : (x.upheld ?? false)
                              ? 'Our answer: your complaint is upheld'
                              : 'Our answer',
                          style: t.titleSmall,
                        ),
                        Text(x.outcome, style: t.bodyMedium),
                      ],
                    ],
                  ),
                ),
                AppCard(
                  title: 'What was said',
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      for (final s in x.steps)
                        Semantics(
                          container: true,
                          label: '${s.fromPlayer ? 'You' : '4draws'}, ${formatEat(s.at)}',
                          child: Align(
                            alignment: s.fromPlayer ? Alignment.centerRight : Alignment.centerLeft,
                            child: Container(
                              margin: const EdgeInsets.only(bottom: Space.sm),
                              padding: const EdgeInsets.all(Space.md),
                              constraints: const BoxConstraints(maxWidth: 520),
                              decoration: BoxDecoration(
                                color: s.fromPlayer ? c.primaryContainer : c.surfaceMuted,
                                borderRadius: BorderRadius.circular(Radii.md),
                              ),
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Text(
                                    '${s.fromPlayer ? 'You' : '4draws'} · ${formatEat(s.at)}',
                                    style: t.labelSmall?.copyWith(color: c.inkMuted),
                                  ),
                                  if (s.body.isNotEmpty) Text(s.body, style: t.bodyMedium),
                                ],
                              ),
                            ),
                          ),
                        ),
                    ],
                  ),
                ),
                if (!x.status.closed)
                  AppCard(
                    title: x.status == ComplaintStatus.awaitingPlayer ? 'We need your answer' : 'Add something',
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        TextField(
                          controller: _reply,
                          minLines: 2,
                          maxLines: 6,
                          maxLength: 4000,
                          decoration: const InputDecoration(labelText: 'Your message'),
                        ),
                        FilledButton(onPressed: _busy ? null : _send, child: Text(_busy ? 'Sending…' : 'Send')),
                      ],
                    ),
                  ),
              ],
            );
          },
        ),
      ],
    );
  }
}
