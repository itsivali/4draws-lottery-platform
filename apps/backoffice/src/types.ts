// Shapes of the /v1/staff answers (api/openapi.yaml, back-office tag).

/**
 * The back-office roles (ADR 0019, 0044): an administrator may do everything staff may; the jackpot manager records
 * manual jackpot funding and is never implied by any other role.
 */
export type Role = 'admin' | 'staff' | 'jackpot_manager' | 'draw_official' | 'auditor'

export interface Me {
  id: string
  name: string
  email: string
  roles: Role[]
  /** signed in with a temporary password: only changing it is allowed until done */
  must_change_password: boolean
  /** false for a member who signs in with Google only: they may set one right after signing in (ADR 0035) */
  has_password?: boolean
  /** the photo of the Google account the member signs in with (ADR 0035) */
  photo_url?: string | null
  /**
   * two-step sign-in (ADR 0047): enrol, set up an authenticator first; code, give a code from it; done, carry on.
   * Absent from servers before two-step sign-in.
   */
  two_step?: 'done' | 'enrol' | 'code'
}

export interface KycSubmission {
  user_id: string
  msisdn: string
  national_id: string
  full_name: string
  date_of_birth: string
  submitted_at: string
}

export interface Draw {
  id: string
  draw_type: 'daily' | 'weekly' | 'monthly' | 'quarterly'
  period_start: string
  period_end: string
  status: 'open' | 'frozen' | 'signed' | 'conducted' | 'approved' | 'paid' | 'voided'
  /** drand: the server picks the winners (ADR 0043); physical: a presenter draws printed slips (ADR 0060) */
  selection_method?: 'drand' | 'physical'
  /** the official reference, printed on slips and certificates: DLY-20261215 */
  reference?: string
  freeze_at: string
  entries: number
  drand_round_at: string | null
  signoffs: { step: 'sign' | 'approve' | 'void' | 'fallback'; attestation: string; signed_at: string; official?: string }[]
  results: { rank: number; amount_kes: number; entry_no: number; ticket_number: string }[]
  voided_reason: string | null
  /** the jackpot figures fixed at the freeze (ADR 0043) */
  pool_base_kes: number | null
  prize_fund_kes: number | null
  company_share_kes: number | null
  entry_list_hash: string | null
  seed_commit: string | null
  drand_round: number | null
  certificate_hash: string | null
  /** a physical draw drawn digitally instead (ADR 0061): when two officials decided it, and why */
  fallback_at?: string | null
  fallback_reason?: string | null
  /** a frozen physical draw with a sealed seed: the last moment it can still fall back (its drand round) */
  fallback_by?: string | null
}

/** A ticket's place in one of its four draws. */
export interface Participation {
  draw_type: Draw['draw_type']
  period_start: string
  period_end: string
  draw_id?: string
  draw_status: Draw['status'] | 'scheduled'
  entry_no?: number
  /** the draw-entry number as printed on the slip (000123): not the ticket number */
  entry_ref?: string
  selection_method?: 'drand' | 'physical'
  won: boolean
  prize_rank?: number
  prize_kes?: number
}

/** A numbered ticket (ADR 0043), with its owner for the back office. */
export interface Ticket {
  id: string
  ticket_number: string
  purchase_id: string
  player_id: string
  price_kes: number
  status: 'paid' | 'refunded'
  purchased_at: string
  purchase_date: string
  config_version: number
  refunded_at?: string
  refund_reason?: string
  draws: Participation[]
  /** when the number says it was issued (ADR 0059) and whether that is the purchase's hour; absent for older numbers */
  number_says?: { issued_at: string; matches: boolean }
}

/** What a ticket number says (GET /v1/staff/ticket-numbers/{number}, ADR 0059). */
export interface NumberCheck {
  number: string
  valid: boolean
  /** which check failed: the shape, the check character, or the date and hour it names */
  reason?: 'format' | 'checksum' | 'date'
  format_ok?: boolean
  checksum_ok?: boolean
  date_ok?: boolean
  /** the start of the hour it names, Nairobi time: not the exact purchase time */
  issued_at?: string
  /** the date and hour it carries; the weekday is worked out from the date */
  encoded?: { year: number; month: number; day: number; weekday: string; hour: number }
}

export type Pool = 'daily' | 'weekly' | 'monthly' | 'quarterly'

/** One jackpot, every figure from the ledger. */
export interface JackpotOverview {
  pool: Pool
  opening_funding_kes: number
  additional_funding_kes: number
  funding_reversed_kes: number
  ticket_contributions_kes: number
  ticket_refunds_kes: number
  carried_forward_kes: number
  reserved_total_kes: number
  awarded_kes: number
  company_share_kes: number
  paid_kes: number
  available_kes: number
  reserved_kes: number
  outstanding_kes: number
  net_kes: number
  current_draw?: { id: string; period_start: string; period_end: string; status: Draw['status'] }
}

/** A manually recorded funding entry (ADR 0044): never independently verified. */
export interface JackpotFunding {
  id: string
  pool: Pool
  funding_type: 'opening' | 'additional'
  amount_kes: number
  source: 'mpesa' | 'bank' | 'other'
  reference?: string
  funded_on: string
  description?: string
  entry_method: 'manual'
  independently_verified: false
  recorded_by: string
  recorded_by_name: string
  journal_id: string
  created_at: string
  reversed_at?: string
  reversal_reason?: string
  reversed_by_name?: string
  reversal_journal_id?: string
}

/** One movement on a jackpot's available, reserved or payable account. */
export interface JackpotMovement {
  entry_id: string
  at: string
  kind: string
  account: 'available' | 'reserved' | 'payable'
  amount_kes: number
  reference_type: string
  reference_id: string
  ticket_number?: string
  draw_period_start?: string
  funding_source?: string
  funding_reference?: string
  created_by: string
  description?: string
  journal_id: string
}

export interface JournalDetail {
  id: string
  kind: string
  reference_type: string
  reference_id: string
  description?: string
  created_at: string
  lines: { account: string; account_name: string; account_type: string; direction: 'D' | 'C'; amount_kes: number; player_id?: string }[]
}

/** A ticket configuration version: the price and its split, the caps. */
export interface TicketConfig {
  id: string
  version: number
  price_kes: number
  daily_kes: number
  weekly_kes: number
  monthly_kes: number
  quarterly_kes: number
  operator_kes: number
  /** set aside for charity from every ticket (ADR 0058) */
  charity_kes: number
  max_per_purchase: number
  max_per_day: number
  effective_from: string
  reason: string
  created_by: string
  created_at: string
}

/** A pool rule version: what a draw pays out of its jackpot. */
export interface PoolRule {
  id: string
  draw_type: Pool
  version: number
  payout_bps: number
  company_bps: number
  carry_forward_bps: number
  weights: number[]
  effective_from: string
  reason: string
  created_by: string
  created_at: string
}

export interface Late { draw_id: string; draw_type: string; period_start: string; status: string; due: string; problem: string }

export interface Payout {
  id: string
  user_id: string
  kind: 'withdrawal' | 'prize'
  status: string
  state: string
  gross_kes: number
  tax_kes: number
  net_kes: number
  debt_repaid_kes: number
  receipt?: string
  reason?: string
  /** a refund to source (ADR 0031): why, which admin asked, and the number that paid in */
  refund?: { reason: string; requested_by: string; msisdn: string }
  /** a held payout: who approved it so far; two different people release it (ADR 0032) */
  approvals?: string[]
  /** a manual payout: the "not paid" settlement one person proposed, waiting for a second to confirm it (ADR 0032) */
  proposal?: { paid: boolean; receipt?: string; reason?: string; by: string; at: string }
  /** a manual payout: the receipt staff claimed from the statement and M-Pesa's answer; '' while it is asked (ADR 0034) */
  check?: { receipt: string; by: string; at: string; outcome: '' | 'confirmed' | 'refuted' | 'no_answer'; detail?: string }
  created_at: string
}

export interface Batch {
  batch_no: number
  events: number
  gross_kes: number
  tax_kes: number
  file_sha256: string
  prepared_by: string
  prepared_at: string
  prn?: string
  remitted_by?: string
  remitted_at?: string
}

export interface Alert {
  id: string
  kind: string
  subject: string
  severity: string
  freezes_payouts: boolean
  summary: string
  /** what the check found: ids, amounts, ages (and escalated_at once a warning became a page) */
  details?: Record<string, unknown>
  first_seen_at: string
  last_seen_at: string
  occurrences: number
  notifications?: number
  acknowledged_by?: string
  acknowledged_at?: string
  ack_note?: string
  resolved_by?: string
  resolved_at?: string
}

export interface Closure { user_id: string; msisdn: string; status: string; requested_at: string }

/** A registered player as the back office lists them (GET /v1/staff/players). */
export interface Player {
  user_id: string
  msisdn: string
  /** where a forgotten password's reset link goes (ADR 0021); null for accounts from before addresses were asked for */
  email: string | null
  /** whether the player opened the link sent to that address (ADR 0040) */
  email_verified: boolean
  kyc_status: 'none' | 'pending' | 'verified' | 'manual_review' | 'rejected'
  status: 'active' | 'suspended' | 'closed'
  phone_verified: boolean
  balance_kes: number
  tickets: number
  created_at: string
  last_sign_in_at: string | null
  closure_requested_at: string | null
  /** from the latest identity submission; empty when the player never submitted one */
  full_name: string
  national_id: string
}

export interface Reconciliation {
  ran_at: string
  ok: boolean
  mismatches: Record<string, string[] | undefined> | null
  attention?: Record<string, string[] | undefined> | null
  totals: Record<string, number> | null
}

/** A report for the Gambling Regulatory Authority (ADR 0051). */
export interface RegulatorReport {
  id: string
  kind: 'draw_result' | 'daily_return' | 'audit_anchor' | 'complaint_referral'
  subject: string
  payload: unknown
  sha256: string
  created_at: string
  submitted_at: string | null
  submitted_by: string | null
  receipt: string
  attempts: number
  last_error: string
}

/** A complaint as staff see it (ADR 0050). */
export interface Complaint {
  id: string
  reference: string
  user_id: string | null
  contact: string
  channel: string
  category: string
  subject: string
  description: string
  related: string
  status: 'open' | 'acknowledged' | 'awaiting_player' | 'resolved' | 'escalated'
  assigned_to: string | null
  acknowledge_by: string
  answer_by: string
  acknowledged_at: string | null
  resolved_at: string | null
  outcome: string
  upheld: boolean | null
  created_by: string
  created_at: string
  updated_at: string
  events?: { id: number; kind: string; body: string; to_player: boolean; actor: string; at: string }[]
}

/** One requirement of the compliance register (ADR 0049). */
export interface Requirement {
  id: string
  area: string
  requirement: string
  source: string
  basis: string
  kind: string
  control: string
  status: string
  owner: string
  /** YYYY-MM-DD */
  review_due: string | null
  notes: string
  updated_at: string
  updated_by: string
  evidence: number
}

/** A kept change: each field's value before and after, and why. */
export interface ChangeRecord {
  id: number
  changes: Record<string, [unknown, unknown]>
  reason: string
  changed_by: string
  at: string
}

export interface RequirementDetail extends Requirement {
  evidence_list: { id: string; title: string; location: string; sha256: string | null; added_by: string; added_at: string }[]
  history: ChangeRecord[]
}

/** A licence, permit or registration (ADR 0049). */
export interface Licence {
  id: string
  name: string
  issuer: string
  reference: string
  status: string
  issued_on: string | null
  expires_on: string | null
  document_location: string
  document_sha256: string | null
  notes: string
  created_at: string
  updated_at: string
  updated_by: string
}

/** A check of the audit log's chain (ADR 0048). */
export interface AuditChainReport {
  ran_at: string
  ok: boolean
  links: number
  /** the last link, hex: noted down elsewhere, it pins the log up to it */
  head: string
  head_seq: number
  /** by kind: row_or_link_changed, row_removed, gap, never_sealed */
  problems: Record<string, string[]>
}

/** A back-office member as admins see them (GET /v1/staff/members). */
export interface StaffMember {
  id: string
  email: string
  name: string
  roles: Role[]
  active: boolean
  invited_by: string
  providers: string[]
  last_sign_in: string | null
  created_at: string
  /** can sign in with a password; must_change_password: it is a temporary one an admin set */
  has_password: boolean
  must_change_password: boolean
  /** when they set up two-step sign-in (ADR 0047), or null; absent from servers before it */
  two_step_since?: string | null
}

/** One platform's counts on one day, or over the range (GET /v1/staff/metrics). Money in whole KES. */
export interface MetricFigures {
  signups: number
  sessions: number
  active_players: number
  tickets: number
  tickets_kes: number
  top_ups: number
  top_ups_kes: number
  withdrawals: number
  withdrawals_kes: number
}

export interface MetricsSummary {
  from: string
  to: string
  platforms: string[]
  days: (MetricFigures & { day: string; platform: string })[]
  totals: (MetricFigures & { platform: string })[]
  all: MetricFigures
}

/** One period's, or a range's, money movements in whole KES (GET /v1/staff/finance). */
export interface Figures {
  deposits_kes: number
  ticket_sales_kes: number
  jackpot_contributions_kes: number
  ticket_revenue_kes: number
  /** the charity share of ticket sales, owed to charity (ADR 0058) */
  charity_kes: number
  jackpot_funding_kes: number
  jackpot_company_share_kes: number
  prizes_awarded_kes: number
  prizes_paid_kes: number
  withdrawals_kes: number
  reversals_kes: number
  excise_kes: number
  tax_withheld_kes: number
  tax_remitted_kes: number
  ggr_kes: number
}

/** How a range is cut: Nairobi days, Monday-start weeks or calendar months, the first and last clipped to the range. */
export type FinanceGroup = 'day' | 'week' | 'month'

/** One day, week or month of the range (start and end inclusive) with its figures and activity. */
export interface FinancePeriod extends Figures {
  start: string
  end: string
  tickets: number
  players: number
  signups: number
}

/** How many of something, and how much money they carry. */
export interface Counted { count: number; kes: number }

/** The top-ups started in one period, by how they ended; reversed ones count among the credited ones too. */
export interface TopUpFunnelPeriod {
  start: string
  end: string
  started: Counted
  credited: Counted
  failed: Counted
  cancelled: Counted
  expired: Counted
  unconfirmed: Counted
  reversed: Counted
  pending_now: Counted
  median_seconds_to_credit: number | null
}

/** The payouts requested in one period, by where they stand now. */
export interface PayoutFunnelPeriod {
  start: string
  end: string
  requested: Counted
  paid: Counted
  failed: Counted
  held: Counted
  manual: Counted
  tax_withheld_kes: number
}

/** One ledger account's line of the trial balance; the balance carries the account's natural sign. */
export interface TrialBalanceAccount {
  code: string
  name: string
  type: 'asset' | 'liability' | 'revenue' | 'expense'
  debits_kes: number
  credits_kes: number
  balance_kes: number
}

export interface FinanceSummary {
  from: string
  to: string
  group: FinanceGroup
  totals: Figures
  periods: FinancePeriod[]
  balances: {
    owed_to_players_kes: number
    player_debt_kes: number
    excise_owed_kes: number
    tax_owed_kes: number
    jackpots_kes: number
    jackpots_reserved_kes: number
    prizes_owed_kes: number
    suspense_kes: number
    mpesa_clearing_kes: number
    b2c_float_kes: number
  }
  activity: { signups: number; tickets: number; players: number }
  /** every journal kind posted in the range */
  by_kind: { kind: string; journals: number; debit_kes: number; credit_kes: number }[]
  /** every account as at the end of the range; balanced is false when a posting is broken */
  trial_balance: { as_at: string; accounts: TrialBalanceAccount[]; debits_kes: number; credits_kes: number; balanced: boolean }
  top_ups: TopUpFunnelPeriod[]
  payouts: PayoutFunnelPeriod[]
  prize_pools: { type: string; balance_kes: number; contributions_kes: number; funded_kes: number; awarded_kes: number; paid_kes: number }[]
  tax: {
    withheld_kes: number
    remitted_kes: number
    awaiting_remittance: { batches: number; kes: number }
    unbatched: { events: number; kes: number }
    oldest_unremitted_age_seconds: number | null
  }
}

/** One stored reconciliation run (GET /v1/staff/reconciliations): findings are counted per kind. */
export interface ReconciliationRun {
  id: string
  area: 'payments' | 'tickets' | 'draws' | 'payouts'
  ran_at: string
  ok: boolean
  mismatches: Record<string, number>
  attention: Record<string, number>
  totals: Record<string, number>
}

/** One top-up (GET /v1/staff/topups). */
export interface TopUpRow {
  id: string
  user_id: string
  msisdn: string
  full_name: string | null
  channel: 'stk' | 'c2b'
  amount_requested_kes: number
  amount_confirmed_kes: number | null
  status: string
  failure_reason: string | null
  result_code: number | null
  receipt: string | null
  sandbox: boolean
  /** the receipt the player gave for an uncredited top-up, and what came of it */
  claimed_receipt: string | null
  claim_status: 'claimed' | 'checking' | 'confirmed' | 'unverified' | 'rejected' | null
  created_at: string
  updated_at: string
  /** on a top-up that pays for tickets ("Buy with M-Pesa", ADR 0057): what became of them; absent for a plain top-up */
  ticket_order?: TicketOrderView
}

/** The tickets an M-Pesa top-up was asked for, and what became of them (ADR 0057). */
export interface TicketOrderView {
  quantity: number
  /** waiting: not credited yet; bought: bought in the credit's transaction; not_bought: the money stayed in the wallet */
  status: 'waiting' | 'bought' | 'not_bought'
  reason: string | null
  purchase_id: string | null
  ticket_numbers: string[]
}

/** Safaricom's STK result, parsed (GET /v1/staff/topups/{id}). */
export interface CallbackView {
  received_at?: string
  result_code: number
  result_desc: string
  amount_kes?: number
  receipt?: string
  payer?: string
  unreadable?: boolean
}

/** Everything about one top-up (GET /v1/staff/topups/{id}). */
export interface TopUpDetail extends TopUpRow {
  merchant_request_id: string | null
  checkout_request_id: string | null
  reversed_at: string | null
  reversal_reason: string | null
  callback: CallbackView | null
  raw_callback?: unknown
  claim: { receipt: string; status: NonNullable<TopUpRow['claim_status']>; claimed_at: string; note: string | null; originator: string | null; result?: unknown } | null
  orphan_callbacks: CallbackView[]
  jobs: { kind: string; state: string; attempt: number; scheduled_at: string; finalized_at: string | null; last_error?: string }[]
  events: AuditEvent[]
  player: { status: string; kyc_status: string; phone_verified: boolean; email: string | null; balance_kes: number; top_ups: number; credited_kes: number; unconfirmed_count: number }
  /** how the platform followed the top-up (ADR 0054); absent from an older server */
  verification?: TopUpVerification
}

/** How an STK top-up was followed: prompt, callback, status queries, deadline (ADR 0054). */
export interface TopUpVerification {
  push_attempted_at: string | null
  prompt_sent_at: string | null
  callback_received_at: string | null
  queries: number
  last_query_at: string | null
  /** pending, paid, failed, waiting_callback, query_budget_spent, or a failure: throttled, unavailable, not_sent, outcome_unknown, auth, rejected */
  last_result: string | null
  next_check_at: string | null
  expires_at: string
  settled_at: string | null
  /** the last thing learnt was that M-Pesa could not be asked: the outcome is unknown, not failed */
  provider_outage: boolean
}

/** What M-Pesa said when an operator asked again (POST /v1/staff/topups/{id}/recheck). */
export interface Recheck {
  outcome: 'credited' | 'paid_without_receipt' | 'failed' | 'cancelled' | 'pending' | 'no_prompt' | 'asking' | 'verifying'
  status: string
  result_code: number | null
  result_desc?: string
}

/** One statement row and what the platform found for it (POST /v1/staff/payments/statement/match). */
export interface StatementMatch {
  row: { line: number; receipt: string; completed_at: string; paid_in_kes: number; withdrawn_kes?: number; party: string; party_number: string; account: string; details: string; status: string }
  kind: 'credited' | 'claimed' | 'matched' | 'ambiguous' | 'unmatched' | 'skipped'
  payment_id?: string
  user_id?: string
  msisdn?: string
  status?: string
  reason?: string
  candidates?: { payment_id: string; user_id: string; msisdn: string; amount_kes: number; status: string; created_at: string; why: string }[]
}

export interface StatementCredit { payment_id: string; receipt: string; amount_kes: number }

export interface StatementReport {
  sha256: string
  rows: number
  skipped?: string[]
  from: string
  to: string
  counts: Record<string, number>
  matches: StatementMatch[]
  missing_from_statement?: { payment_id: string; user_id: string; receipt: string; amount_kes: number; created_at: string }[]
  to_credit: StatementCredit[]
}

export interface StatementApplied {
  import_id: string
  credited: number
  credited_kes: number
  results: { payment_id: string; receipt: string; amount_kes: number; credited: boolean; error?: string }[]
}

export interface StatementImport {
  id: string
  imported_by: string
  imported_at: string
  filename: string
  sha256: string
  rows: number
  matched: number
  credited: number
  credited_kes: number
}

/** One audit record (GET /v1/staff/activity). */
export interface AuditEvent {
  id: string
  at: string
  actor_type: 'system' | 'player' | 'staff'
  actor_id: string | null
  action: string
  entity_type: string
  entity_id: string | null
  details: Record<string, unknown>
}

/** The system's state (GET /v1/staff/system). */
export interface SystemState {
  now: string
  settings: {
    daraja: string
    sandbox_settlement: boolean
    /** callback (sandbox settlement: the status query is never asked) or status_query; absent from an older server */
    stk_settlement?: string
    top_up_min_kes: number
    top_up_cooldown_s: number
    buy_goods: boolean
    paybill: boolean
    payouts: boolean
    email: boolean
    google_sign_in: boolean
    apple_sign_in: boolean
    attestation: string
    kyc_registry: boolean
    alerts_delivery: string
    heartbeat: boolean
    workers: string
    started_at: string
    version?: string
    ticket_price_kes: number | null
    ticket_config_version: number | null
  }
  jobs: { kind: string; state: string; count: number }[]
  failed_jobs: { id: number; kind: string; state: string; attempt: number; last_error: string; at: string }[]
  /** when each kind last finished and next runs (absent from an older server) */
  job_runs?: { kind: string; last_completed_at: string | null; next_at: string | null }[]
  reconciliations: { area: string; ran_at: string | null; ok: boolean | null }[]
  open_alerts: number
  players: number
  tickets_today: number
  top_ups_pending: number
  top_ups_unconfirmed: number
  receipt_claims: number
  /** pending top-ups whose checks are late: their verify job is not running (absent from an older server) */
  top_ups_overdue?: number
  /** the shared limiter in front of Daraja (ADR 0054); null when top-ups are off, absent from an older server */
  daraja_guard?: { available: boolean; cooldown_s: number; in_flight: number; open_circuits: string[] } | null
}

/** One player's timeline (GET /v1/staff/players/{id}): what happened to them and their money (owner, 2026-10-31). */
export interface PlayerTimeline {
  player: Player
  wallet: {
    balance_kes: number
    /** what the player owes after reversed top-ups */
    debt_kes: number
    transactions: { id: string; kind: string; amount_kes: number; journal_id: string; reference: string | null; created_at: string }[]
  }
  top_ups: {
    id: string
    channel: 'stk' | 'c2b'
    status: string
    amount_requested_kes: number
    amount_confirmed_kes: number | null
    receipt: string | null
    failure_reason: string | null
    result_code: number | null
    created_at: string
  }[]
  tickets: {
    count: number
    last: { ticket_id: string; ticket_number: string; purchase_date: string; price_kes: number; status: 'paid' | 'refunded'; won_kes: number; created_at: string }[]
  }
  payouts: { id: string; kind: 'prize' | 'withdrawal'; state: string; gross_kes: number; tax_kes: number; net_kes: number; receipt: string | null; created_at: string }[]
  identity: {
    /** submissions' outcomes, newest first, without the personal data they carry */
    kyc: { id: string; status: string; provider: string; reviewed_by: string | null; reason: string | null; created_at: string }[]
    sessions: { id: string; platform: string; created_at: string; revoked_at: string | null; revoked_reason: string | null; device_verdict: string }[]
    /** every change of the account's status, newest first (ADR 0030); from is null for the first */
    status_history: { id: number; from: string | null; to: 'active' | 'suspended' | 'closed'; actor_type: 'player' | 'staff' | 'system' | null; actor: string | null; reason: string | null; at: string }[]
    /** where sign-ups and money moves came from, newest first (ADR 0031); country null when the edge said nothing */
    locations: { id: number; action: 'signup' | 'topup' | 'ticket' | 'withdrawal'; country: string | null; refused: boolean; at: string }[]
    closure_requested_at: string | null
  }
  limits: {
    deposit: { period: 'daily' | 'weekly' | 'monthly'; amount_kes: number; effective_from: string; pending: boolean }[]
    /** spending limits on tickets; absent from servers older than the limit */
    spend?: { period: 'daily' | 'weekly' | 'monthly'; amount_kes: number; effective_from: string; pending: boolean }[]
    /** loss limits (spent on tickets less prizes won); absent from servers older than the limit */
    loss?: { period: 'daily' | 'weekly' | 'monthly'; amount_kes: number; effective_from: string; pending: boolean }[]
    /** daily play-time limits (ADR 0064): amount_kes holds minutes */
    session?: { period: 'daily'; amount_kes: number; effective_from: string; pending: boolean }[]
    /** how often the app reminds the player how long they have played, 0 when they turned it off; absent from older servers */
    reality_check_minutes?: number
    restriction: { kind: 'timeout' | 'self_exclusion'; until: string | null } | null
  }
  /** audit records about the player, newest first */
  events: AuditEvent[]
}

/** GET /v1/staff/alerts: a page of alerts, newest first, and how many of each kind are open (ADR 0025). */
export interface AlertKindCount { kind: string; open: number }
export interface AlertsPage { alerts: Alert[]; next_before: string | null; kinds: AlertKindCount[] }
export type AlertState = 'open' | 'acknowledged' | 'resolved' | 'all'

/** One thing that happened to an alert: raised, escalated, alert.acknowledged, resolved. */
export interface AlertEvent { at: string; event: string; actor: string; note?: string }

/** GET /v1/staff/alerts/{id}: the alert, the check that owns it and its history. */
export interface AlertDetail extends Alert { check: string; history: AlertEvent[] }

/** One recorded change of the operating mode (ADR 0027). */
export interface OperatingChange {
  id: string
  mode: 'disabled' | 'sandbox' | 'live'
  reason: string
  changed_by: string
  at: string
  licence_reference?: string
}

/** A request to operate with real money, waiting for a second admin. */
export interface LiveRequest {
  id: string
  licence_reference: string
  approval_reference: string
  evidence_sha256: string
  evidence_location: string
  reason: string
  requested_by: string
  at: string
}

/** The operating mode (GET /v1/staff/operating). */
export interface OperatingState {
  status: { mode: 'disabled' | 'sandbox' | 'live'; configured: 'disabled' | 'sandbox' | 'live'; real_money: boolean; last_change: OperatingChange | null }
  live_requests: LiveRequest[]
  history: OperatingChange[]
}

/** A transaction-monitoring case (ADR 0033). */
export interface AmlCase {
  id: string
  user_id: string
  msisdn?: string
  rule: 'deposit_velocity' | 'in_out_little_play' | 'failed_topups' | 'shared_id_number' | 'shared_device' | 'manual'
  status: 'open' | 'closed'
  hold: boolean
  hold_by?: string
  evidence: Record<string, unknown>
  opened_by?: string
  outcome?: string
  opened_at: string
  updated_at: string
  closed_at?: string
  closed_by?: string
  events?: { action: string; staff?: string; note?: string; at: string }[]
}

/** A monitoring rule as it stands; pending_approval until the compliance owner approves its thresholds. */
export interface AmlRule {
  rule: Exclude<AmlCase['rule'], 'manual'>
  enabled: boolean
  params: Record<string, number>
  approval_reference?: string
  pending_approval: boolean
  default: boolean
}

/** A money area's switch (ADR 0036): running, or paused by a member for a reason. */
export interface AreaSwitch {
  area: 'top-ups' | 'tickets' | 'withdrawals' | 'payouts'
  paused: boolean
  reason?: string
  changed_by?: string
  at?: string
}

/** Physical draws (ADR 0060): what GET /v1/staff/physical/draws/{id} answers. */
export interface ManifestCheck { checked_by: string; ok: boolean; computed_hash: string; entry_count: number; checked_at: string }
export interface Manifest {
  id: string; draw_id: string; reference: string; format: string; entry_count: number; first_no: number; last_no: number
  number_width: number; hash_alg: string; manifest_hash: string; generator: string; frozen_at: string; checks: ManifestCheck[]; verified: boolean
}
export type BatchStatus = 'generated' | 'downloaded' | 'printed' | 'discrepancy' | 'reconciled' | 'active' | 'revoked' | 'destroyed'
export interface PrintBatch {
  id: string; draw_id: string; manifest_id: string; manifest_hash: string; version: number; reference: string; slip_count: number
  first_no: number; last_no: number; slips_per_page: number; sandbox: boolean; pdf_sha256: string; pdf_bytes: number; pdf_pages: number
  filename: string; status: BatchStatus; generated_by: string; generated_at: string; first_downloaded_at?: string
  printed_by?: string; printed_at?: string; printed_count?: number; counted_by?: string; counted_at?: string
  counted?: number; missing?: number; damaged?: number; extra?: number; count_note?: string
  approved_by?: string; approved_at?: string; revoke_requested_by?: string; revoke_requested_at?: string; revoke_reason?: string
  revoked_by?: string; revoked_at?: string; destruction_by?: string; destruction_at?: string; destruction_note?: string
  destruction_witness?: string; destroyed_at?: string
  events: { action: string; actor: string; details: Record<string, unknown>; at: string }[]
}
export type SessionStatus = 'preparing' | 'ready' | 'live' | 'paused' | 'on_hold' | 'completed' | 'cancelled'
export interface DrawSession {
  id: string; draw_id: string; batch_id: string; location: string; drum_ref: string; slips_in_drum: number; prep_note?: string
  prepared_by: string; prepared_at: string; witnessed_by?: string; witnessed_at?: string; status: SessionStatus
  started_at?: string; completed_at?: string; events: { action: string; actor: string; reason?: string; at: string }[]
}
export interface CheckItem { key: string; label: string; done: boolean; detail?: string }
export interface Position { rank: number; amount_kes: number; status: 'open' | 'pending' | 'confirmed'; entry_ref?: string }
export interface Selection {
  id: string; seq: number; entry_no: number; entry_ref: string; outcome: 'winner' | 'set_aside'; rank?: number; amount_kes?: number
  status: 'pending' | 'confirmed' | 'rejected'; recorded_by: string; recorded_at: string; confirmed_by?: string; confirmed_at?: string
  rejected_by?: string; rejected_at?: string; reject_reason?: string; ticket_number?: string; user_id?: string; replayed?: boolean
}
export interface DrawException {
  id: string; draw_id: string; session_id: string; selection_id?: string; kind: string; announced_no?: string; description: string
  witnesses: string; evidence?: string; reported_by: string; reported_at: string; status: 'open' | 'resolved'
  resolution?: string; resolution_note?: string; resolved_by?: string; resolved_at?: string
}
export interface PhysicalState {
  draw: Omit<Draw, 'signoffs'> & { signoffs: { step: 'sign' | 'approve' | 'void' | 'fallback'; official?: string; attestation: string; signed_at: string }[] }
  manifest: Manifest | null; batches: PrintBatch[]; session: DrawSession | null; checklist: CheckItem[]; positions: Position[]
  current_rank?: number; selections: Selection[]; exceptions: DrawException[]; players: number; remaining_entries: number
  can_complete: boolean; names: Record<string, string>
}
export interface DrawDisplay {
  reference: string; draw_type: Draw['draw_type']; period_start: string; period_end: string; status: Draw['status']
  session_status?: SessionStatus; sandbox: boolean; entries: number; prize_fund_kes: number; current_rank?: number; confirming: boolean
  positions: { rank: number; amount_kes: number; confirmed: boolean; entry_ref?: string }[]
}
export interface RegisterEntry { entry_no: number; entry_ref: string; ticket_number: string; player: string; paid_at: string; status: string }
export interface Verification { draw_id: string; reference: string; status: string; ok: boolean; published: boolean; checks: { check: string; ok: boolean; detail?: string }[]; statement: string }
