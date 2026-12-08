import '../../../core/widgets/status_pill.dart';
import '../domain/wallet_models.dart';

String txLabel(String kind) => switch (kind) {
  'deposit' => 'M-Pesa top-up',
  'deposit_excise' => 'Excise duty on top-up',
  'ticket' => 'Ticket',
  'ticket_refund' => 'Ticket refunded',
  'withdrawal' => 'Withdrawal to M-Pesa',
  'prize' => 'Prize',
  'refund' => 'Refund',
  'adjustment' => 'Adjustment',
  'reversal' => 'Top-up reversed by M-Pesa',
  'debt_recovery' => 'Repayment of reversed top-up',
  'test_credit' => 'Test credit (not real money)',
  _ => kind,
};

(StatusTone, String) topUpStatus(TopUpStatus s) => switch (s) {
  TopUpStatus.pending => (StatusTone.pending, 'Pending M-Pesa confirmation'),
  TopUpStatus.credited => (StatusTone.success, 'Credited'),
  TopUpStatus.failed => (StatusTone.error, 'Not completed'),
  TopUpStatus.unconfirmed => (StatusTone.warning, 'Not confirmed yet · being checked'),
  TopUpStatus.reversed => (StatusTone.warning, 'Reversed by M-Pesa'),
};

/// A line under an uncredited top-up about the receipt the player gave, or may give.
String? receiptClaimLine(TopUp t) => switch (t.claim?.status) {
  ReceiptClaimStatus.claimed || ReceiptClaimStatus.checking => 'Receipt ${t.claim!.receipt} sent · being confirmed',
  ReceiptClaimStatus.unverified => 'Receipt ${t.claim!.receipt} not confirmed yet · our team is checking',
  ReceiptClaimStatus.rejected => 'Receipt ${t.claim!.receipt} not accepted',
  ReceiptClaimStatus.confirmed => null,
  null => t.status == TopUpStatus.unconfirmed ? 'Got an M-Pesa message? Tap to enter the receipt' : null,
};

(StatusTone, String) payoutStatus(PayoutStatus s) => switch (s) {
  PayoutStatus.processing => (StatusTone.pending, 'Processing'),
  PayoutStatus.paid => (StatusTone.success, 'Paid'),
  PayoutStatus.failed => (StatusTone.error, 'Failed · money returned to wallet'),
};

/// What happened to a top-up that did not credit, in the player's words; null when the server gave no reason.
String? topUpReasonText(String? reason) => switch (reason) {
  'cancelled' => 'The M-Pesa prompt was cancelled on your phone. Nothing was taken.',
  'no_answer' => 'The M-Pesa prompt was not answered in time, or did not reach your phone. Nothing was taken.',
  'wrong_pin' => 'The M-Pesa PIN was wrong. Nothing was taken; try again.',
  'insufficient_funds' => 'Your M-Pesa balance was too low for this amount. Nothing was taken.',
  'declined' => 'M-Pesa declined the payment. Nothing was taken.',
  'mpesa_refused' => 'M-Pesa refused to send the prompt. Nothing was taken; try again in a few minutes.',
  'mpesa_busy' => 'M-Pesa was too busy to send the prompt. Nothing was taken; try again in a few minutes.',
  'mpesa_unreachable' =>
    'M-Pesa did not answer us when we asked it to send the prompt. If no prompt came, nothing was taken.',
  'no_reply' =>
    'M-Pesa never told us what happened to the prompt. If no prompt came and no money left your M-Pesa, '
        'nothing was paid.',
  'not_allowed' => 'Your account could not top up when the prompt was due. Open Account for details.',
  'mpesa_unavailable' =>
    'M-Pesa was unavailable, so we could not ask it whether this payment went through. It has not failed: we are '
        'checking it.',
  _ => null,
};

/// What a pending top-up is waiting for, from the stage the server reports; null for a stage it does not know.
String? topUpPendingText(String? stage) => switch (stage) {
  'requested' => 'Sending the M-Pesa prompt to your phone…',
  'prompt_sent' =>
    'Approve the M-Pesa prompt on your phone with your PIN. M-Pesa then confirms it, usually within a minute.',
  'confirming' =>
    'M-Pesa has answered. We are confirming the payment before crediting it; this can take a few minutes.',
  _ => null,
};
