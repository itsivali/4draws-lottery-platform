import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../app/theme/tokens.dart';
import '../../../core/formatting/money.dart';
import '../../../core/formatting/phone.dart';
import '../../../core/widgets/app_card.dart';
import '../../../core/widgets/async_view.dart';
import '../../../core/widgets/busy_button.dart';
import '../../../core/widgets/confirm_sheet.dart';
import '../../../core/widgets/content_frame.dart';
import '../../../core/widgets/inline_banner.dart';
import '../../../core/widgets/skeleton.dart';
import '../../../core/widgets/status_pill.dart';
import '../../account/application/account_providers.dart';
import '../../account/domain/account_models.dart';
import '../application/money_flows.dart';
import '../application/settlement_flow.dart';
import '../application/top_up_cooldown.dart';
import '../application/wallet_providers.dart';
import '../domain/wallet_models.dart';
import 'amount_form.dart';
import 'money_flow_view.dart';
import 'receipt_claim_card.dart';
import 'top_up_cooldown_note.dart';
import 'wallet_copy.dart';

class TopUpScreen extends ConsumerStatefulWidget {
  const TopUpScreen({super.key});

  @override
  ConsumerState<TopUpScreen> createState() => _TopUpScreenState();
}

class _TopUpScreenState extends ConsumerState<TopUpScreen> {
  final _form = GlobalKey<FormState>();
  final _amount = TextEditingController();

  @override
  void dispose() {
    _amount.dispose();
    super.dispose();
  }

  Future<void> _submit(Account account, MoneyFlow<TopUp> m) async {
    if (!_form.currentState!.validate()) return;
    final amount = int.parse(_amount.text);
    final ok = await confirmAction(
      context,
      title: 'Top up ${formatKes(amount)}?',
      facts: [('Amount', formatKes(amount)), ('M-Pesa prompt goes to', formatMsisdn(account.msisdn))],
      note:
          'Approve the prompt on your phone with your M-Pesa PIN. Your wallet is credited the full amount once '
          'M-Pesa confirms the payment. Tax is only withheld from prizes.',
      confirmLabel: 'Send M-Pesa prompt',
    );
    if (!ok || !mounted) return;
    m.submit(amount);
  }

  @override
  Widget build(BuildContext context) {
    final account = ref.watch(accountProvider);
    final topUps = ref.watch(topUpsProvider);
    final bounds = ref.watch(walletStatementProvider).value?.topUp ?? TopUpBounds.fallback;
    final m = ref.watch(topUpFlowProvider);
    final readyAt = ref.watch(topUpCooldownProvider);
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    return PageScaffold(
      title: 'Top up with M-Pesa',
      children: [
        AsyncView(
          value: account,
          what: 'your account',
          onRetry: () => ref.invalidate(accountProvider),
          data: (a) {
            // the national ID is checked before the first withdrawal (ADR 0022), not before a top-up
            return ValueListenableBuilder<SettlementState<TopUp>>(
              valueListenable: m.flow.state,
              builder: (context, s, _) {
                // the server's list decides whether a top-up may start: not known yet, not started yet
                if (s.stage == SettlementStage.ready && topUps.isLoading && !topUps.hasValue) {
                  return const SkeletonLines();
                }
                final pendingOnServer = topUps.value?.where((x) => x.status == TopUpStatus.pending).firstOrNull;
                if (s.stage == SettlementStage.ready && pendingOnServer != null) {
                  return _PendingElsewhere(topUp: pendingOnServer, onTrack: () => m.flow.track(pendingOnServer));
                }
                final started = s.stage != SettlementStage.ready && s.stage != SettlementStage.refused;
                return Form(
                  key: _form,
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      AppCard(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          children: [
                            Row(
                              children: [
                                ExcludeSemantics(child: Icon(Icons.phone_iphone_rounded, color: c.primary)),
                                const SizedBox(width: Space.md),
                                Expanded(
                                  child: Column(
                                    crossAxisAlignment: CrossAxisAlignment.start,
                                    children: [
                                      Text(
                                        'The prompt goes to your account number, ${formatMsisdn(a.msisdn)}. It cannot be sent to another number.',
                                        style: t.bodyMedium,
                                      ),
                                      if (!a.phoneVerified) ...[
                                        const SizedBox(height: Space.xs),
                                        Text(
                                          'Approving this first prompt also confirms that the number is yours.',
                                          style: t.bodySmall,
                                        ),
                                      ],
                                    ],
                                  ),
                                ),
                              ],
                            ),
                            const SizedBox(height: Space.xl),
                            AmountField(
                              controller: _amount,
                              min: bounds.minKes,
                              max: bounds.maxKes,
                              quick: bounds.quickPicks,
                              label: 'Amount',
                              enabled: !started,
                            ),
                            const SizedBox(height: Space.xl),
                            if (!started)
                              TopUpCooldownGate(
                                readyAt: readyAt,
                                builder: (context, ready, note) => Column(
                                  crossAxisAlignment: CrossAxisAlignment.stretch,
                                  children: [
                                    BusyButton(
                                      label: 'Continue',
                                      busy: false,
                                      onPressed: ready ? () => _submit(a, m) : null,
                                    ),
                                    if (note != null) ...[const SizedBox(height: Space.sm), note],
                                  ],
                                ),
                              ),
                          ],
                        ),
                      ),
                      if (s.stage != SettlementStage.ready) ...[
                        const SizedBox(height: Space.lg),
                        AppCard(
                          child: SettlementStatusView<TopUp>(
                            flow: m.flow,
                            pendingText:
                                'Approve the M-Pesa prompt on your phone. M-Pesa then confirms it, usually within a '
                                'minute; if it takes longer we keep checking for up to 15 minutes.',
                            describe: (x) => switch (x.status) {
                              TopUpStatus.credited => (
                                StatusTone.success,
                                'Credited',
                                '${formatKes(x.amountConfirmedKes ?? x.amountRequestedKes)} paid. Your balance is updated.',
                              ),
                              TopUpStatus.failed => (
                                StatusTone.error,
                                'Not completed',
                                topUpReasonText(x.reason) ?? 'M-Pesa did not confirm a payment. Usually nothing was taken and you can try again.',
                              ),
                              TopUpStatus.unconfirmed => (
                                StatusTone.warning,
                                'Not confirmed yet',
                                '${x.reason == 'no_reply' ? 'M-Pesa never told us what happened to the prompt. ' : ''}'
                                    'M-Pesa has not confirmed this payment to us. If you got an M-Pesa message for it, '
                                    'the money was taken and we credit it once we have checked the statement; you '
                                    'will not be charged again. If no money left your M-Pesa, nothing was paid.',
                              ),
                              TopUpStatus.reversed => (
                                StatusTone.warning,
                                'Reversed',
                                'M-Pesa took this payment back.',
                              ),
                              TopUpStatus.pending => (StatusTone.pending, 'Waiting for M-Pesa', ''),
                            },
                            below: (x) => x.status == TopUpStatus.unconfirmed || x.status == TopUpStatus.failed
                                ? ReceiptClaimCard(
                                    topUp: x,
                                    compact: x.status == TopUpStatus.failed,
                                    onChanged: m.flow.refresh,
                                  )
                                : null,
                            onDone: () {
                              m.flow.reset();
                              context.go('/wallet');
                            },
                          ),
                        ),
                        // after a prompt, how long until the next one may be asked for
                        TopUpCooldownGate(
                          readyAt: readyAt,
                          builder: (context, ready, note) => note == null
                              ? const SizedBox.shrink()
                              : Padding(
                                  padding: const EdgeInsets.only(top: Space.md),
                                  child: note,
                                ),
                        ),
                      ],
                    ],
                  ),
                );
              },
            );
          },
        ),
      ],
    );
  }
}

class _PendingElsewhere extends StatelessWidget {
  const _PendingElsewhere({required this.topUp, required this.onTrack});

  final TopUp topUp;
  final VoidCallback onTrack;

  @override
  Widget build(BuildContext context) => InlineBanner(
    tone: StatusTone.pending,
    title: 'A top-up is still pending',
    message:
        'Your top-up of ${formatKes(topUp.amountRequestedKes)} has not been confirmed yet. To avoid paying twice, a new '
        'top-up can start once this one is settled.',
    actionLabel: 'Follow its status',
    onAction: onTrack,
  );
}
