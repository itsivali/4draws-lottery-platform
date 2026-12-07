import '../../../core/api/json.dart';

/// What a complaint can be about (GET /v1/complaints), with the words the app shows.
const complaintCategories = <(String, String)>[
  ('payment', 'A top-up or payment'),
  ('ticket', 'A ticket'),
  ('draw', 'A draw'),
  ('prize', 'A prize'),
  ('withdrawal', 'A withdrawal'),
  ('account', 'My account'),
  ('responsible_gambling', 'Playing safely'),
  ('other', 'Something else'),
];

enum ComplaintStatus {
  open,
  acknowledged,
  awaitingPlayer,
  resolved,
  escalated;

  static ComplaintStatus from(String s) => switch (s) {
    'open' => open,
    'acknowledged' => acknowledged,
    'awaiting_player' => awaitingPlayer,
    'resolved' => resolved,
    'escalated' => escalated,
    _ => open,
  };

  bool get closed => this == resolved || this == escalated;
}

/// One step of a complaint the player sees: their own words, or 4draws's.
class ComplaintStep {
  const ComplaintStep({required this.kind, required this.body, required this.fromPlayer, required this.at});

  factory ComplaintStep.fromJson(JsonObject j) =>
      ComplaintStep(kind: j.str('kind'), body: j.str('body'), fromPlayer: j.str('actor') == 'you', at: j.instant('at'));

  final String kind;
  final String body;
  final bool fromPlayer;
  final DateTime at;
}

/// A complaint as the player sees it (ADR 0050).
class Complaint {
  const Complaint({
    required this.id,
    required this.reference,
    required this.category,
    required this.subject,
    required this.description,
    required this.related,
    required this.status,
    required this.answerBy,
    required this.createdAt,
    this.outcome = '',
    this.upheld,
    this.steps = const [],
  });

  factory Complaint.fromJson(JsonObject j) => Complaint(
    id: j.str('id'),
    reference: j.str('reference'),
    category: j.str('category'),
    subject: j.str('subject'),
    description: j.str('description'),
    related: j.strOrNull('related') ?? '',
    status: ComplaintStatus.from(j.str('status')),
    answerBy: j.instant('answer_by'),
    createdAt: j.instant('created_at'),
    outcome: j.strOrNull('outcome') ?? '',
    upheld: j.raw['upheld'] as bool?,
    steps: j.raw['events'] is List ? j.list('events', ComplaintStep.fromJson) : const [],
  );

  final String id;
  final String reference;
  final String category;
  final String subject;
  final String description;
  final String related;
  final ComplaintStatus status;
  final DateTime answerBy;
  final DateTime createdAt;
  final String outcome;
  final bool? upheld;
  final List<ComplaintStep> steps;
}
