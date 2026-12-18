import '../../../core/api/json.dart';

/// The kinds of notice (ADR 0066), with the words the settings show.
const noticeKinds = <(String, String, String)>[
  ('tickets', 'Your raffle numbers', 'When you buy tickets: each ticket’s numbers in the four draws'),
  ('draw_day', 'Draw about to start', 'When a draw with your numbers in it is about to be drawn'),
  ('results', 'Results', 'When a draw you are in has its result, with the winning numbers'),
];

/// One in-app notice (GET /v1/notices).
class Notice {
  const Notice({
    required this.id,
    required this.kind,
    required this.title,
    required this.body,
    required this.createdAt,
    required this.read,
    this.drawId,
  });

  factory Notice.fromJson(JsonObject j) {
    final data = j.objectOrNull('data');
    return Notice(
      id: j.str('id'),
      kind: j.str('kind'),
      title: j.str('title'),
      body: j.str('body'),
      createdAt: j.instant('created_at'),
      read: j.instantOrNull('read_at') != null,
      drawId: data?.strOrNull('draw_id'),
    );
  }

  final String id;
  final String kind;
  final String title;
  final String body;
  final DateTime createdAt;
  final bool read;

  /// The draw the notice is about (draw day and results), for a link to it.
  final String? drawId;
}

/// A page of notices and how many of the player's notices are unread.
class NoticePage {
  const NoticePage({required this.notices, required this.unread, this.nextBefore});

  factory NoticePage.fromJson(JsonObject j) => NoticePage(
    notices: j.list('notices', Notice.fromJson),
    unread: j.integer('unread'),
    nextBefore: j.strOrNull('next_before'),
  );

  final List<Notice> notices;
  final int unread;
  final String? nextBefore;
}
