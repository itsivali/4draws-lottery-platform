// JSON shaped exactly like the Go handlers write it (internal/api/*.go), for tests and the fake API.

/// A ticket's four draws, all open, for a ticket bought on 26 Oct 2026 (a Monday).
List<Map<String, Object?>> participationJson() => [
  for (final (type, start, end) in [
    ('daily', '2026-10-26', '2026-10-26'),
    ('weekly', '2026-10-26', '2026-11-01'),
    ('monthly', '2026-10-01', '2026-10-31'),
    ('quarterly', '2026-10-01', '2026-12-31'),
  ])
    {'draw_type': type, 'period_start': start, 'period_end': end, 'draw_status': 'open', 'won': false},
];

/// What one ticket gives each jackpot under the configuration in force in these fixtures.
Map<String, Object?> contributionsJson({int daily = 5, int weekly = 3, int monthly = 2, int quarterly = 1}) => {
  'daily_kes': daily,
  'weekly_kes': weekly,
  'monthly_kes': monthly,
  'quarterly_kes': quarterly,
};

/// The entries of [tickets] tickets, as the server counts them.
Map<String, Object?> entriesJson(int tickets) => {
  'daily': tickets,
  'weekly': tickets,
  'monthly': tickets,
  'quarterly': tickets,
  'total': 4 * tickets,
};

Map<String, Object?> ticketJson({
  String id = 'ticket-1',
  String number = '4D7K-M2QX-9H3A',
  String purchase = 'pur-1',
}) => {
  'id': id,
  'ticket_number': number,
  'purchase_id': purchase,
  'price_kes': 50,
  'status': 'paid',
  'purchased_at': '2026-10-26T10:00:00+03:00',
  'purchase_date': '2026-10-26',
  'draws': participationJson(),
  'jackpot_contributions': contributionsJson(),
};

Map<String, Object?> purchaseJson({String id = 'pur-1', List<Map<String, Object?>>? tickets, int balance = 950}) {
  final list = tickets ?? [ticketJson(purchase: id)];
  return {
    'id': id,
    'quantity': list.length,
    'unit_price_kes': 50,
    'total_kes': 50 * list.length,
    'purchased_at': '2026-10-26T10:00:00+03:00',
    'tickets': list,
    'entries': entriesJson(list.length),
    'balance_kes': balance,
  };
}

Map<String, Object?> ticketConfigJson({int remaining = 50}) => {
  'price_kes': 50,
  'max_per_purchase': 10,
  'max_per_day': 50,
  'remaining_today': remaining,
};

List<Map<String, Object?>> jackpotsJson() => [
  for (final (type, kes, perTicket, start, end, closes) in [
    ('daily', 12500, 5, '2026-10-26', '2026-10-26', '2026-10-27T00:00:00+03:00'),
    ('weekly', 48000, 3, '2026-10-26', '2026-11-01', '2026-11-02T00:00:00+03:00'),
    ('monthly', 150000, 2, '2026-10-01', '2026-10-31', '2026-11-01T00:00:00+03:00'),
    ('quarterly', 420000, 1, '2026-10-01', '2026-12-31', '2027-01-01T00:00:00+03:00'),
  ])
    {
      'draw_type': type,
      'jackpot_kes': kes,
      'per_ticket_kes': perTicket,
      'period_start': start,
      'period_end': end,
      'closes_at': closes,
      'drawn_at': closes.replaceFirst('00:00:00', '09:00:00'),
      'entries': 0,
      'draw_id': 'draw-$type',
    },
];

Map<String, Object?> drawJson({
  String id = 'draw-1',
  String type = 'daily',
  String status = 'open',
  List<Map<String, Object?>> results = const [],
}) {
  final frozen = status != 'open';
  final conducted = ['conducted', 'approved', 'paid'].contains(status);
  return {
    'id': id,
    'draw_type': type,
    'period_start': '2026-10-26',
    'period_end': '2026-10-26',
    'status': status,
    'freeze_at': '2026-10-27T00:05:00+03:00',
    'entries': frozen ? 42 : 0,
    'entry_list_hash': frozen ? 'e' * 64 : null,
    'seed_commit': frozen ? 'f' * 64 : null,
    'drand_round': frozen ? 123456 : null,
    'drand_round_at': frozen ? '2026-10-27T09:00:00+03:00' : null,
    'revealed_seed': conducted ? 'a' * 64 : null,
    'beacon': conducted ? {'round': 123456, 'randomness': 'b' * 64, 'signature': 'c' * 96} : null,
    'certificate_hash': conducted ? 'd' * 64 : null,
    'voided_reason': null,
    'rerun_of': null,
    'signoffs': <Object>[],
    'results': results,
  };
}

Map<String, Object?> walletJson({int balance = 850, int debt = 0}) => {
  'balance_kes': balance,
  'debt_kes': debt,
  'transactions': [
    {
      'id': 'tx-3',
      'kind': 'ticket',
      'amount_kes': -100,
      'reference_type': 'ticket_purchase',
      'reference_id': 'pur-1',
      'created_at': '2026-10-26T10:00:00+03:00',
    },
    {
      'id': 'tx-2',
      'kind': 'deposit_excise',
      'amount_kes': -50,
      'reference_type': 'payment',
      'reference_id': 'pay-1',
      'created_at': '2026-10-26T09:00:00+03:00',
    },
    {
      'id': 'tx-1',
      'kind': 'deposit',
      'amount_kes': 1000,
      'reference_type': 'payment',
      'reference_id': 'pay-1',
      'created_at': '2026-10-26T09:00:00+03:00',
    },
  ],
  'next_before': null,
};

Map<String, Object?> topUpJson({
  String id = 'pay-1',
  String status = 'pending',
  int amount = 500,
  int? confirmed,
  Map<String, Object?>? claim,
  String? stage,
  int? nextCheckInS,
  String? reason,
  String createdAt = '2026-10-26T09:00:00+03:00',
}) => {
  'id': id,
  'status': status,
  'amount_requested_kes': amount,
  'amount_confirmed_kes': confirmed,
  'created_at': createdAt,
  'receipt_claim': ?claim,
  'stage': ?stage,
  'next_check_in_s': ?nextCheckInS,
  'reason': ?reason,
  'settled': status != 'pending',
  'needs_attention': status == 'unconfirmed',
};

Map<String, Object?> payoutJson({String id = 'po-1', String status = 'processing', int amount = 400}) => {
  'id': id,
  'kind': 'withdrawal',
  'status': status,
  'amount_kes': amount,
  'tax_kes': 0,
  'debt_repaid_kes': 0,
  'net_kes': amount,
  'receipt': status == 'paid' ? 'SGH000001' : null,
  'created_at': '2026-10-26T11:00:00+03:00',
};

Map<String, Object?> accountJson({
  String kyc = 'verified',
  bool phoneVerified = true,
  String status = 'active',
  Map<String, Object?>? restriction,
  String? closureRequestedAt,
}) => {
  'user_id': 'user-1',
  'msisdn': '254712345678',
  'phone_verified': phoneVerified,
  'kyc_status': kyc,
  'status': status,
  'created_at': '2026-10-01T09:00:00+03:00',
  'restriction': restriction,
  'closure_requested_at': closureRequestedAt,
};

Map<String, Object?> problemJson(int status, String slug, String title, [String? detail]) => {
  'type': 'https://lottery.example/problems/$slug',
  'title': title,
  'status': status,
  'detail': ?detail,
};

/// Three tickets, oldest first (the fake answers newest first): one whose four draws are all done, one that won its
/// daily draw and is still in the other three, and one bought today and in play.
List<Map<String, Object?>> sampleTickets() {
  Map<String, Object?> draw(
    String type,
    String start,
    String end,
    String status, {
    int? prize,
    String? ref,
    bool physical = false,
  }) => {
    'draw_type': type,
    'entry_no': ?(ref == null ? null : int.parse(ref)),
    'entry_ref': ?ref,
    'selection_method': physical ? 'physical' : 'drand',
    'period_start': start,
    'period_end': end,
    'draw_status': status,
    'draw_id': 'draw-$type-$start',
    'won': prize != null,
    'prize_rank': ?(prize == null ? null : 1),
    'prize_kes': ?prize,
  };
  // t1 comes as an older server sent it (no contributions), t2 under an earlier split, t3 under today's
  Map<String, Object?> ticket(
    String id,
    String number,
    String at,
    String day,
    List<Map<String, Object?>> draws, {
    Map<String, Object?>? contributions,
  }) => {
    'id': id,
    'ticket_number': number,
    'purchase_id': 'pur-$id',
    'price_kes': 50,
    'status': 'paid',
    'purchased_at': at,
    'purchase_date': day,
    'draws': draws,
    'jackpot_contributions': ?contributions,
  };
  return [
    ticket('t1', '3HZE-1T8V-PMA4', '2026-09-28T20:40:00+03:00', '2026-09-28', [
      draw('daily', '2026-09-28', '2026-09-28', 'paid', ref: '000412'),
      draw('weekly', '2026-09-28', '2026-10-04', 'paid', ref: '001093'),
      draw('monthly', '2026-09-01', '2026-09-30', 'paid', ref: '004210'),
      draw('quarterly', '2026-07-01', '2026-09-30', 'paid', ref: '012881'),
    ]),
    ticket('t2', 'R0W9-DM57-Q066', '2026-12-10T09:12:00+03:00', '2026-12-10', [
      draw('daily', '2026-12-10', '2026-12-10', 'approved', prize: 188, ref: '000077'),
      draw('weekly', '2026-12-07', '2026-12-13', 'open'),
      draw('monthly', '2026-12-01', '2026-12-31', 'open', ref: '000331', physical: true),
      draw('quarterly', '2026-10-01', '2026-12-31', 'open', ref: '002904', physical: true),
    ], contributions: contributionsJson(daily: 14, weekly: 11, monthly: 8, quarterly: 7)),
    ticket('t3', 'K7QM-W2ZD-9XHT', '2026-12-11T14:58:00+03:00', '2026-12-11', [
      draw('daily', '2026-12-11', '2026-12-11', 'open', ref: '000184', physical: true),
      draw('weekly', '2026-12-07', '2026-12-13', 'open'),
      draw('monthly', '2026-12-01', '2026-12-31', 'open', ref: '000332', physical: true),
      draw('quarterly', '2026-10-01', '2026-12-31', 'open', ref: '002905', physical: true),
    ], contributions: contributionsJson()),
  ];
}
