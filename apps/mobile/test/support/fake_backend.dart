import 'dart:async';
import 'dart:convert';

import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

import 'fixtures.dart';

/// An in-memory stand-in for the Go API (api/openapi.yaml), for widget and integration tests. It keeps the same
/// rules that matter to the app: the server numbers tickets, purchases are idempotent per key, a top-up stays pending until
/// "Daraja" confirms it, refusals come back as problem+json. Nothing like this ships in the app.
class FakeBackend {
  FakeBackend({this.kyc = 'verified', this.phoneVerified = true, this.balance = 1000});

  String kyc;
  bool phoneVerified;
  int balance;
  int debt = 0;

  /// The smallest top-up the "server" accepts (TOP_UP_MIN_KES; KES 1 while testing with real money).
  int topUpMin = 10;

  /// The least seconds between two prompts (TOP_UP_COOLDOWN; 0: none), counted from the last top-up started.
  int topUpCooldownS = 0;
  DateTime? _lastTopUp;

  int get _topUpWaitS {
    final last = _lastTopUp;
    if (topUpCooldownS == 0 || last == null) return 0;
    final left = last.add(Duration(seconds: topUpCooldownS)).difference(DateTime.now()).inMilliseconds;
    return left <= 0 ? 0 : (left / 1000).ceil();
  }

  /// The withdrawal range, or null while the "server" has no M-Pesa B2C (withdrawals unavailable).
  Map<String, Object?>? withdrawBounds = {'min_kes': 50, 'max_kes': 150000};
  Map<String, Object?>? restriction;
  String? closureRequestedAt;

  /// How many copies of the player's data were asked for.
  int dataCopies = 0;

  /// Tickets bought today (the daily limit is 50, the price KES 50).
  int ticketsToday = 0;

  /// The player's spending limits on tickets by period (PUT /v1/rg/limits with kind spend). Only the daily one is
  /// enforced here, against today's tickets; lowering and raising both apply at once.
  final spendLimits = <String, int>{};

  /// The player's daily play-time limit in minutes (kind session, ADR 0064), and the minutes active today.
  int? sessionMinutes;
  int activeMinutesToday = 12;

  /// The player's loss limits by period (kind loss). Only the daily one is enforced, against today's tickets less
  /// [wonToday].
  final lossLimits = <String, int>{};
  int wonToday = 0;

  /// The player's complaints (POST /v1/complaints), by id, each with its steps.
  final complaints = <String, Map<String, Object?>>{};

  /// The player's in-app notices (ADR 0066), newest first, and which kinds they switched off.
  final notices = <Map<String, Object?>>[];
  final noticePreferences = <String, bool>{'tickets': true, 'draw_day': true, 'results': true};

  /// How often the app reminds the player (PUT /v1/rg/reality-check), and the session starts it was asked about.
  int realityCheckMinutes = 60;
  final realityCheckSince = <String>[];
  final tickets = <Map<String, Object?>>[];
  final txs = <Map<String, Object?>>[];
  int purchases = 0;

  /// The next purchase commits but its answer is lost (the client sees a dropped connection).
  /// What the account gave at sign-up (owner, 2026-10-30), as GET /v1/kyc reports it.
  Map<String, Object?>? declared = {'first_name': 'Jane', 'second_name': 'Wanjiru', 'national_id': '12345678'};

  /// Where the declared identity stands, as GET /v1/account reports it: none, declared, submitted or verified.
  String identityStatus = 'declared';

  /// A problem slug POST /v1/account/identity answers with 409 (`identity-declared`, `kyc-state`), or null to accept.
  String? declareRefusal;

  /// The devices signed in (GET /v1/account/sessions), newest first, this one marked.
  final sessions = <Map<String, Object?>>[
    {
      'id': 'sess-2',
      'platform': 'web',
      'device_verdict': 'none',
      'created_at': '2026-10-24T20:00:00+03:00',
      'last_used_at': '2026-10-25T20:30:00+03:00',
      'current': false,
    },
    {
      'id': 'sess-1',
      'platform': 'android',
      'device_verdict': 'passed',
      'created_at': '2026-10-20T09:00:00+03:00',
      'last_used_at': '2026-10-26T08:00:00+03:00',
      'current': true,
    },
  ];

  /// The Google or Apple identities linked to the account (GET /v1/account/sign-ins).
  final linkedSignIns = <Map<String, Object?>>[];

  static bool _identityMissing(Map<String, Object?> body) =>
      [body['first_name'], body['second_name'], body['national_id']].any((v) => v is! String || v.trim().isEmpty);

  bool loseNextPurchaseAnswer = false;

  /// Every request fails as if offline.
  bool offline = false;

  /// How many status checks a top-up stays pending for before it is credited (null: stays pending).
  int? topUpPendingPolls = 2;

  /// How a top-up ends after [topUpPendingPolls]: `credited` (default), `unconfirmed` (M-Pesa never confirmed it) or
  /// `failed`, each but the first with [topUpReason] when set.
  String topUpOutcome = 'credited';

  /// Why a top-up that did not credit failed, as the server says it (`no_answer`, `mpesa_busy`, ...).
  String? topUpReason;

  /// What M-Pesa says about a receipt the player gives for an uncredited top-up, on the next read: `confirmed`
  /// (credited), `unverified` (left for the team) or `checking` (no answer yet).
  String claimOutcome = 'confirmed';
  final topUps = <String, Map<String, Object?>>{};

  /// Tickets an M-Pesa top-up pays for (POST /v1/tickets/mpesa, ADR 0057), by top-up id.
  final ticketOrders = <String, int>{};
  final _topUpPolls = <String, int>{};

  /// A top-up's view with its ticket order, if it pays for tickets.
  Map<String, Object?> _withOrder(String id, Map<String, Object?> t) {
    final q = ticketOrders[id];
    if (q == null) return t;
    final existing = (topUps[id]?['ticket_order'] as Map<String, Object?>?) ?? {'quantity': q, 'status': 'waiting'};
    final order = switch (t['status']) {
      'failed' => {'quantity': q, 'status': 'not_bought', 'reason': 'not_paid'},
      _ => existing,
    };
    return {...t, 'ticket_order': order};
  }

  /// When a top-up that pays for tickets is credited, the server buys them in the same step.
  void _fulfil(String id) {
    final q = ticketOrders[id];
    if (q == null) return;
    final r = _buy(q);
    final order = r.statusCode == 201
        ? {'quantity': q, 'status': 'bought', 'tickets': (jsonDecode(r.body) as Map<String, Object?>)['tickets']}
        : {'quantity': q, 'status': 'not_bought', 'reason': 'daily_limit'};
    topUps[id] = {...topUps[id]!, 'ticket_order': order};
  }

  final _claimReads = <String, int>{};

  /// M-Pesa answers about a claimed receipt on the second read after the claim (the first still shows it sent).
  void _settleClaim(String id, {bool count = true}) {
    final t = topUps[id];
    final claim = t?['receipt_claim'] as Map<String, Object?>?;
    if (t == null || claim == null || claim['status'] != 'claimed') return;
    final reads = _claimReads[id] = (_claimReads[id] ?? 0) + (count ? 1 : 0);
    if (reads < 2) return;
    final amount = t['amount_requested_kes']! as int;
    switch (claimOutcome) {
      case 'confirmed':
        topUps[id] = topUpJson(
          id: id,
          status: 'credited',
          amount: amount,
          confirmed: amount,
          claim: {'receipt': claim['receipt'], 'status': 'confirmed'},
        );
        balance += amount;
        phoneVerified = true;
      case 'unverified':
        topUps[id] = {
          ...t,
          'receipt_claim': {
            'receipt': claim['receipt'],
            'status': 'unverified',
            'note': 'M-Pesa did not confirm the receipt: The transaction receipt number does not exist.',
          },
        };
      default:
        topUps[id] = {
          ...t,
          'receipt_claim': {'receipt': claim['receipt'], 'status': 'checking'},
        };
    }
  }

  final payouts = <String, Map<String, Object?>>{};
  final draws = <Map<String, Object?>>[
    drawJson(id: 'draw-daily', status: 'open'),
    drawJson(
      id: 'draw-done',
      type: 'weekly',
      status: 'approved',
      results: [
        {'rank': 1, 'amount_kes': 5000, 'entry_no': 17, 'ticket_number': 'QX7M-2D4K-9H3A'},
      ],
    ),
  ];

  /// What GET /v1/auth/providers answers: Google and Apple on offer, or {} for neither (ADR 0020).
  Map<String, Object?> providers = {
    'google': {'client_id': 'web-client.apps.googleusercontent.com'},
    'apple': {'client_id': 'ke.co.fourdraws.web'},
  };

  /// The Google or Apple ID tokens that already sign in to an account; others get 409 sso-not-linked.
  final ssoAccounts = <String>{};

  /// The account's email address (null for one from before addresses were asked for) and whether it has a password.
  /// Google tokens whose address is on an account that has not confirmed it (ADR 0041).
  final ssoUnconfirmed = <String>{};

  String? email = 'jane@example.com';

  /// Whether the address is confirmed (ADR 0040); changing it makes it a new claim.
  bool emailVerified = true;

  /// How many times the confirmation link was asked for again.
  int verificationLinks = 0;

  /// The player's names, from the identity submission (null before any).
  String? firstName = 'Jane';
  String? secondName = 'Wanjiru';
  bool hasPassword = true;

  /// The operating mode GET /v1/status reports (ADR 0027); null answers 404, as an api without one would.
  String? operatingMode;

  /// The web addresses the app opened in the browser (policy pages).
  final opened = <Uri>[];

  /// The Google account's photo (ADR 0035); and whether the sign-in is too old to set a first password.
  String? photoUrl;
  bool signInStale = false;

  /// Whether the "server" can email reset links; the addresses it was asked to email.
  bool resetsConfigured = true;
  final resetRequests = <String>[];

  final requests = <http.Request>[];
  final _idempotent = <String, http.Response>{};
  int _ids = 0;
  String access = 'access-1';
  bool signedIn = false;

  /// Refresh tokens are refused (the session was revoked).
  bool refreshFails = false;

  /// The jackpots GET /v1/jackpots reports; a test changes them to see the app follow the server.
  List<Map<String, Object?>> jackpots = jackpotsJson();

  /// While set, GET /v1/jackpots waits for it (to see the loading state); [jackpotsFail] makes it answer 503.
  Completer<void>? jackpotsGate;
  bool jackpotsFail = false;

  late final http.Client client = MockClient(_handle);

  /// Whether GET /v1/payments/events streams (off: it answers 503 and the app keeps polling).
  bool liveEvents = false;

  /// How many times the app opened the event stream, and the streams now open.
  int eventConnections = 0;
  final _streams = <StreamController<List<int>>>[];
  int get openStreams => _streams.length;

  /// The client the app streams through (the web's Fetch client, dart:io elsewhere).
  late final http.Client streamingClient = MockClient.streaming((r, _) async {
    if (r.url.path != '/v1/payments/events') return http.StreamedResponse(Stream.value(utf8.encode('{}')), 404);
    if (r.headers['Authorization'] != 'Bearer $access') {
      return http.StreamedResponse(
        Stream.value(utf8.encode(jsonEncode(problemJson(401, 'unauthorized', 'Unauthorized')))),
        401,
        headers: {'content-type': 'application/problem+json'},
      );
    }
    if (!liveEvents || offline) {
      return http.StreamedResponse(
        Stream.value(utf8.encode(jsonEncode(problemJson(503, 'unavailable', 'Unavailable')))),
        503,
        headers: {'content-type': 'application/problem+json', 'retry-after': '60'},
      );
    }
    eventConnections++;
    late final StreamController<List<int>> c;
    c = StreamController<List<int>>(onCancel: () => _streams.remove(c));
    _streams.add(c);
    // the snapshot (oldest first), then ready, as the server does
    for (final t in topUps.values.toList().reversed) {
      c.add(_event('payment', t));
    }
    c.add(_event('ready', <String, Object?>{}));
    return http.StreamedResponse(c.stream, 200, headers: {'content-type': 'text/event-stream'});
  });

  List<int> _event(String name, Object data) => utf8.encode('event: $name\ndata: ${jsonEncode(data)}\n\n');

  /// M-Pesa confirms a top-up now (as [topUpOutcome] says) and the server announces it on every open stream.
  void settleTopUpLive(String id) {
    final t = topUps[id]!;
    final amount = t['amount_requested_kes']! as int;
    if (topUpOutcome == 'credited') {
      topUps[id] = _withOrder(id, topUpJson(id: id, status: 'credited', amount: amount, confirmed: amount));
      balance += amount;
      phoneVerified = true;
      _fulfil(id);
    } else {
      topUps[id] = _withOrder(id, {...topUpJson(id: id, status: topUpOutcome, amount: amount), 'reason': ?topUpReason});
    }
    for (final c in [..._streams]) {
      c.add(_event('payment', topUps[id]!));
    }
  }

  /// The server ends every stream (a deploy restarts the instance): the app reconnects.
  void dropStreams() {
    for (final c in [..._streams]) {
      unawaited(c.close());
    }
    _streams.clear();
  }

  static const _json = {'content-type': 'application/json'};

  http.Response _ok(Object body, [int status = 200]) => http.Response(jsonEncode(body), status, headers: _json);
  http.Response _problem(int status, String slug, String title, [String? detail]) => http.Response(
    jsonEncode(problemJson(status, slug, title, detail)),
    status,
    headers: {'content-type': 'application/problem+json'},
  );

  Future<http.Response> _handle(http.Request r) async {
    requests.add(r);
    if (offline) throw http.ClientException('offline');
    if (r.url.path == '/v1/jackpots') await jackpotsGate?.future;
    final path = r.url.path;
    final method = r.method;
    final key = r.headers['Idempotency-Key'];
    if (method != 'GET' && (key == null || key.isEmpty)) {
      return _problem(400, 'idempotency-key-required', 'Idempotency-Key required');
    }
    final public =
        path == '/v1/auth/login' ||
        path == '/v1/auth/signup' ||
        path == '/v1/auth/refresh' ||
        path == '/v1/auth/providers' ||
        path == '/v1/status' ||
        path == '/v1/auth/password/forgot' ||
        path == '/v1/auth/password/reset' ||
        path == '/v1/auth/email/verify' ||
        path.startsWith('/v1/auth/sso/') ||
        path == '/v1/jackpots' ||
        (method == 'GET' && path.startsWith('/v1/draws') && !path.endsWith('/mine'));
    if (!public && r.headers['Authorization'] != 'Bearer $access') {
      return _problem(401, 'unauthenticated', 'Authentication required');
    }
    if (key != null && _idempotent.containsKey('$path|$key')) {
      final stored = _idempotent['$path|$key']!;
      return http.Response(
        stored.body,
        stored.statusCode == 201 ? 200 : stored.statusCode,
        headers: {...stored.headers, 'idempotent-replay': 'true'},
      );
    }
    final res = _route(method, path, r);
    if (key != null && res.statusCode < 500) _idempotent['$path|$key'] = res;
    if (path == '/v1/tickets' && method == 'POST' && loseNextPurchaseAnswer) {
      loseNextPurchaseAnswer = false;
      throw http.ClientException('connection reset after commit');
    }
    return res;
  }

  Map<String, Object?> get _body => const {};

  http.Response _route(String method, String path, http.Request r) {
    final body = r.body.isEmpty ? _body : jsonDecode(r.body) as Map<String, Object?>;
    final tokens = {
      'access_token': access,
      'refresh_token': 'refresh-1',
      'expires_at': DateTime.now().toUtc().add(const Duration(hours: 1)).toIso8601String(),
    };
    switch ((method, path)) {
      case ('POST', '/v1/auth/login'):
        if (body['password'] != 'correct horse battery') {
          return _problem(401, 'invalid-credentials', 'Invalid phone number or password');
        }
        signedIn = true;
        return _ok(tokens);
      case ('POST', '/v1/auth/signup'):
        if (_identityMissing(body)) return _problem(400, 'invalid-identity', 'Check your names and ID number');
        if (body['email'] == null) {
          return _problem(400, 'invalid-email', 'Invalid email address');
        }
        if (body['email'] == 'taken@example.com') {
          return _problem(
            409,
            'email-registered',
            'This email address already has an account',
            'sign in instead, or use another address',
          );
        }
        email = body['email'] as String;
        signedIn = true;
        return _ok(tokens, 201);
      case ('POST', '/v1/auth/password/forgot'):
        if ((body['email'] as String? ?? '').isEmpty) {
          return _problem(400, 'invalid-email', 'An email address is required');
        }
        if (!resetsConfigured) {
          return _problem(503, 'unavailable', 'Password reset by email is not configured');
        }
        resetRequests.add(body['email'] as String);
        return http.Response('', 202);
      case ('POST', '/v1/auth/password/reset'):
        if (body['token'] != 'good-link') {
          return _problem(410, 'invalid-token', 'This link has expired or was already used', 'ask for a new one');
        }
        if ((body['new_password'] as String).length < 8) {
          return _problem(400, 'weak-password', 'Password too weak', 'too short');
        }
        return http.Response('', 204);
      case ('PUT', '/v1/account/email'):
        if (hasPassword && body['current_password'] != 'correct horse battery') {
          return _problem(403, 'wrong-password', 'Current password is incorrect');
        }
        if (body['email'] == 'taken@example.com') {
          return _problem(
            409,
            'email-registered',
            'This email address already has an account',
            'sign in instead, or use another address',
          );
        }
        if (email != body['email']) emailVerified = false;
        email = body['email'] as String;
        return http.Response('', 204);
      case ('POST', '/v1/account/email/verification'):
        if (emailVerified) return _problem(409, 'email-already-verified', 'Your email address is already confirmed');
        verificationLinks++;
        return http.Response('', 202);
      case ('POST', '/v1/auth/email/verify'):
        if (body['token'] != 'good-link') {
          return _problem(410, 'invalid-token', 'This link has expired or was already used');
        }
        emailVerified = true;
        return http.Response('', 204);
      case ('GET', '/v1/auth/providers'):
        return _ok(providers);
      case ('POST', '/v1/auth/sso/google') || ('POST', '/v1/auth/sso/apple'):
        if (body['nonce'] == null || body['id_token'] == null) {
          return _problem(400, 'invalid-body', 'Invalid body');
        }
        if (ssoUnconfirmed.contains(body['id_token'])) {
          return _problem(409, 'sso-email-unverified', 'Confirm your email address first');
        }
        if (!ssoAccounts.contains(body['id_token'])) {
          return _problem(
            409,
            'sso-not-linked',
            'No account is linked to this identity',
            'give your phone number to create one',
          );
        }
        signedIn = true;
        return _ok(tokens);
      case ('POST', '/v1/auth/sso/google/signup') || ('POST', '/v1/auth/sso/apple/signup'):
        if (body['id_token'] == 'expired-token') {
          return _problem(401, 'invalid-token', 'Invalid token');
        }
        if (ssoAccounts.contains(body['id_token'])) {
          return _problem(409, 'sso-already-linked', 'This identity already signs in to an account');
        }
        if (_identityMissing(body)) return _problem(400, 'invalid-identity', 'Check your names and ID number');
        final digits = (body['msisdn'] as String? ?? '').replaceAll(' ', '');
        if (!RegExp(r'^(\+?254|0)[17]\d{8}$').hasMatch(digits)) {
          return _problem(
            400,
            'invalid-msisdn',
            'Invalid phone number',
            'use a Kenyan mobile number such as 0712345678',
          );
        }
        if (digits.endsWith('999999')) {
          return _problem(409, 'phone-registered', 'This number already has an account', 'sign in instead');
        }
        ssoAccounts.add(body['id_token'] as String);
        signedIn = true;
        return _ok(tokens, 201);
      case ('POST', '/v1/auth/refresh'):
        if (refreshFails) {
          return _problem(401, 'invalid-token', 'Invalid token');
        }
        return _ok(tokens);
      case ('POST', '/v1/auth/logout'):
        signedIn = false;
        return http.Response('', 204);
      case ('GET', '/v1/account'):
        return _ok({
          ...accountJson(
            kyc: kyc,
            phoneVerified: phoneVerified,
            restriction: restriction,
            closureRequestedAt: closureRequestedAt,
          ),
          'email': email,
          'email_verified': emailVerified && email != null,
          'has_password': hasPassword,
          'photo_url': photoUrl,
          'first_name': firstName,
          'second_name': secondName,
          'identity': {
            'status': identityStatus,
            'national_id_hint': identityStatus == 'none' ? null : (declared?['national_id'] as String?)?.substring(5),
          },
        });
      case ('POST', '/v1/account/identity'):
        if (_identityMissing(body)) return _problem(400, 'invalid-identity', 'Check your names and ID number');
        if (declareRefusal == 'kyc-state') {
          return _problem(
            409,
            'kyc-state',
            'Your identity is already submitted for verification',
            'the name on that submission is the one shown',
          );
        }
        if (declareRefusal != null || identityStatus != 'none') {
          return _problem(
            409,
            'identity-declared',
            'Your names and ID number are already on your account',
            'they are checked, not changed, before your first withdrawal; contact support if they are wrong',
          );
        }
        firstName = (body['first_name'] as String).trim();
        secondName = (body['second_name'] as String).trim();
        declared = {'first_name': firstName, 'second_name': secondName, 'national_id': body['national_id']};
        identityStatus = 'declared';
        return http.Response('', 204);
      case ('GET', '/v1/account/sessions'):
        return _ok({'sessions': sessions});
      case ('POST', '/v1/account/sessions/revoke-others'):
        sessions.removeWhere((s) => s['current'] != true);
        return http.Response('', 204);
      case ('POST', '/v1/auth/password/set'):
        if (hasPassword) {
          return _problem(409, 'password-exists', 'Your account has a password; change it with the current one');
        }
        if (signInStale) {
          return _problem(
            403,
            'sign-in-again',
            'Sign in again to set a password',
            'for your security, sign out, sign in with Google or Apple, then set it within 10 minutes',
          );
        }
        hasPassword = true;
        return http.Response('', 204);
      case ('GET', '/v1/account/sign-ins'):
        return _ok({'password': hasPassword, 'providers': linkedSignIns});
      case ('POST', '/v1/account/data-export'):
        dataCopies++;
        if (dataCopies > 1) {
          return _problem(429, 'data-export-too-soon', 'A copy was sent in the last 24 hours');
        }
        return _ok({
          'sent_to': 'j***@example.com',
          'requested_at': '2026-10-26T12:00:00+03:00',
          'next_allowed_at': '2026-10-27T12:00:00+03:00',
        }, 202);
      case ('POST', '/v1/account/closure'):
        closureRequestedAt ??= '2026-10-26T12:00:00+03:00';
        return _ok({'closure_requested_at': closureRequestedAt}, 202);
      case ('GET', '/v1/kyc'):
        return _ok({'status': kyc, 'declared': declared});
      case ('POST', '/v1/kyc'):
        kyc = 'manual_review';
        return _ok({'status': kyc}, 202);
      case ('GET', '/v1/tickets/config'):
        return _ok(ticketConfigJson(remaining: 50 - ticketsToday));
      case ('POST', '/v1/tickets'):
        return _buy(body['quantity']! as int);
      case ('GET', '/v1/tickets'):
        return _ok({'tickets': tickets.reversed.toList(), 'next_before': null});
      case ('GET', '/v1/jackpots'):
        if (jackpotsFail) return _problem(503, 'unavailable', 'Service unavailable');
        return _ok({'jackpots': jackpots});
      case ('GET', '/v1/wallet'):
        return _ok({
          'balance_kes': balance,
          'debt_kes': debt,
          'transactions': txs.reversed.toList(),
          'next_before': null,
          'top_up': {'min_kes': topUpMin, 'max_kes': 250000, 'wait_s': _topUpWaitS, 'cooldown_s': topUpCooldownS},
          'withdraw': withdrawBounds,
        });
      case ('GET', '/v1/payments'):
        for (final id in topUps.keys.toList()) {
          _settleClaim(id, count: false); // the list shows what the single reads settled
        }
        return _ok({'payments': topUps.values.toList().reversed.toList()});
      case ('POST', '/v1/payments/topups'):
        if (kyc != 'verified') {
          return _problem(403, 'kyc-required', 'Identity verification required');
        }
        final id = 'pay-${++_ids}';
        final amount = body['amount_kes']! as int;
        if (amount < topUpMin) {
          return _problem(400, 'invalid-amount', 'Invalid amount');
        }
        if (_topUpWaitS > 0) {
          return _problem(429, 'top-up-cooldown', 'Wait a moment before topping up again');
        }
        _lastTopUp = DateTime.now();
        topUps[id] = topUpJson(id: id, status: 'pending', amount: amount);
        _topUpPolls[id] = 0;
        return _ok(topUps[id]!, 202);
      case ('POST', '/v1/tickets/mpesa'):
        final quantity = (body['quantity'] as int?) ?? 1;
        if (restriction != null) {
          return _problem(403, 'restricted', 'Your account is restricted');
        }
        final short = 50 * quantity - balance;
        if (short <= 0) {
          return _problem(
            409,
            'balance-enough',
            'Your wallet already holds the price of these tickets; buy them from it',
          );
        }
        if (_topUpWaitS > 0) {
          return _problem(429, 'top-up-cooldown', 'Wait a moment before topping up again');
        }
        final id = 'pay-${++_ids}';
        _lastTopUp = DateTime.now();
        ticketOrders[id] = quantity;
        topUps[id] = _withOrder(id, topUpJson(id: id, status: 'pending', amount: short > topUpMin ? short : topUpMin));
        _topUpPolls[id] = 0;
        return _ok(topUps[id]!, 202);
      case ('GET', '/v1/payouts'):
        return _ok({'payouts': payouts.values.toList().reversed.toList()});
      case ('POST', '/v1/payouts/withdrawals'):
        final amount = body['amount_kes']! as int;
        if (amount > balance) {
          return _problem(409, 'insufficient-funds', 'Your balance is below the amount');
        }
        balance -= amount;
        final id = 'po-${++_ids}';
        payouts[id] = payoutJson(id: id, amount: amount);
        return _ok(payouts[id]!, 201);
      case ('GET', '/v1/status'):
        if (operatingMode == null) return _problem(404, 'not-found', 'Not found');
        return _ok({
          'operating_mode': operatingMode,
          'real_money': operatingMode == 'live',
          'money_moves': operatingMode != 'disabled',
        });
      case ('GET', '/v1/draws'):
        return _ok({'draws': draws});
      case ('GET', '/v1/rg/limits'):
        Map<String, Object?> limit(Map<String, int> m, String p) => {
          'current': m[p] == null ? null : {'amount_kes': m[p], 'effective_from': '2026-10-26T10:00:00+03:00'},
          'pending': null,
        };
        return _ok({
          'limits': {
            'daily': {'current': null, 'pending': null},
            'weekly': {'current': null, 'pending': null},
            'monthly': {'current': null, 'pending': null},
          },
          'spend_limits': {
            for (final p in const ['daily', 'weekly', 'monthly']) p: limit(spendLimits, p),
          },
          'loss_limits': {
            for (final p in const ['daily', 'weekly', 'monthly']) p: limit(lossLimits, p),
          },
          'session': {
            'active_minutes_today': activeMinutesToday,
            'resets_at': '2026-10-27T00:00:00+03:00',
            'current': sessionMinutes == null
                ? null
                : {'minutes': sessionMinutes, 'effective_from': '2026-10-26T10:00:00+03:00'},
            'pending': null,
          },
        });
      case ('PUT', '/v1/rg/limits'):
        if (body['kind'] == 'spend') spendLimits[body['period']! as String] = body['amount_kes']! as int;
        if (body['kind'] == 'loss') lossLimits[body['period']! as String] = body['amount_kes']! as int;
        if (body['kind'] == 'session') sessionMinutes = body['minutes']! as int;
        return _ok({'amount_kes': body['amount_kes'], 'effective_from': '2026-10-26T10:00:00+03:00'});
      case ('GET', '/v1/notices'):
        final limit = int.tryParse(r.url.queryParameters['limit'] ?? '') ?? 20;
        return _ok({
          'notices': notices.take(limit).toList(),
          'unread': notices.where((n) => n['read_at'] == null).length,
          'next_before': null,
        });
      case ('POST', '/v1/notices/read'):
        var marked = 0;
        for (final n in notices) {
          if (n['read_at'] == null) {
            n['read_at'] = '2026-10-26T10:05:00+03:00';
            marked++;
          }
        }
        return _ok({'marked': marked});
      case ('GET', '/v1/notices/preferences'):
        return _ok(noticePreferences);
      case ('PUT', '/v1/notices/preferences'):
        for (final e in body.entries) {
          noticePreferences[e.key] = e.value! as bool;
        }
        return _ok(noticePreferences);
      case ('GET', '/v1/complaints'):
        return _ok({
          'complaints': [
            for (final c in complaints.values.toList().reversed) {...c, 'events': null},
          ],
          'categories': [
            'payment',
            'ticket',
            'draw',
            'prize',
            'withdrawal',
            'account',
            'responsible_gambling',
            'other',
          ],
        });
      case ('POST', '/v1/complaints'):
        if ((body['subject'] as String? ?? '').trim().isEmpty ||
            (body['description'] as String? ?? '').trim().isEmpty) {
          return _problem(400, 'invalid-complaint', 'Check the complaint');
        }
        final id = 'cmp-${++_ids}';
        complaints[id] = {
          'id': id,
          'reference': 'C-2026-0000${complaints.length + 1}',
          'category': body['category'],
          'subject': body['subject'],
          'description': body['description'],
          'related': body['related'] ?? '',
          'status': 'open',
          'acknowledge_by': '2026-10-28T10:00:00+03:00',
          'answer_by': '2026-11-09T10:00:00+03:00',
          'created_at': '2026-10-26T10:00:00+03:00',
          'outcome': '',
          'upheld': null,
          'events': [
            {
              'id': 1,
              'kind': 'lodged',
              'body': body['description'],
              'to_player': true,
              'actor': 'you',
              'at': '2026-10-26T10:00:00+03:00',
            },
          ],
        };
        return _ok(complaints[id]!, 201);
      case ('GET', '/v1/rg/reality-check'):
        final since = r.url.queryParameters['since'];
        if (since != null) realityCheckSince.add(since);
        return _ok({
          'interval_minutes': realityCheckMinutes,
          'choices': [15, 30, 60, 120, 0],
          if (since != null) ...{'since': since, 'spent_kes': ticketsToday * 50, 'won_kes': wonToday},
        });
      case ('PUT', '/v1/rg/reality-check'):
        final m = body['interval_minutes'];
        if (m is! int || !const [15, 30, 60, 120, 0].contains(m)) {
          return _problem(400, 'invalid-interval', 'Invalid reminder interval');
        }
        realityCheckMinutes = m;
        return _ok({
          'interval_minutes': m,
          'choices': [15, 30, 60, 120, 0],
        });
      case ('POST', '/v1/rg/timeout'):
        restriction = {'kind': 'timeout', 'until': '2026-10-27T12:00:00+03:00'};
        return http.Response('', 204);
      case ('POST', '/v1/rg/self-exclusion'):
        restriction = {'kind': 'self_exclusion', 'until': null};
        // as the server does (ADR 0030): every session ends
        access = 'access-revoked';
        refreshFails = true;
        return http.Response('', 204);
    }
    if (method == 'POST' && path.startsWith('/v1/payments/') && path.endsWith('/receipt')) {
      final id = path.split('/')[3];
      final t = topUps[id];
      if (t == null) {
        return _problem(404, 'not-found', 'Not found');
      }
      final receipt = (body['receipt']! as String).trim().toUpperCase();
      if (!RegExp(r'^[A-Z0-9]{10}$').hasMatch(receipt)) {
        return _problem(400, 'invalid-receipt', 'Check the receipt', 'an M-Pesa receipt is 10 letters and digits');
      }
      switch (t['status']) {
        case 'pending':
          return _problem(409, 'still-settling', 'This top-up is still being confirmed');
        case 'credited' || 'reversed':
          return _problem(409, 'not-claimable', 'This top-up is already credited');
      }
      final open = (t['receipt_claim'] as Map<String, Object?>?)?['status'];
      if (open == 'claimed' || open == 'checking') {
        return _problem(409, 'claim-open', 'A receipt is already being checked for this top-up');
      }
      topUps[id] = {
        ...t,
        'receipt_claim': {'receipt': receipt, 'status': 'claimed'},
      };
      _claimReads[id] = 0;
      return _ok({'receipt': receipt, 'status': 'claimed'}, 202);
    }
    if (method == 'GET' && path.startsWith('/v1/payments/')) {
      final id = path.split('/').last;
      final t = topUps[id];
      if (t == null) {
        return _problem(404, 'not-found', 'Not found');
      }
      _settleClaim(id);
      final polls = _topUpPolls[id] = _topUpPolls[id]! + 1;
      if (topUpPendingPolls != null && polls >= topUpPendingPolls! && t['status'] == 'pending') {
        final amount = t['amount_requested_kes']! as int;
        if (topUpOutcome == 'unconfirmed' || topUpOutcome == 'failed') {
          topUps[id] = _withOrder(id, {
            ...topUpJson(id: id, status: topUpOutcome, amount: amount),
            'reason': ?topUpReason,
          });
        } else {
          topUps[id] = _withOrder(id, topUpJson(id: id, status: 'credited', amount: amount, confirmed: amount));
          balance += amount; // the operator pays the deposit excise
          phoneVerified = true;
          _fulfil(id);
        }
      }
      return _ok(topUps[id]!);
    }
    if (path.startsWith('/v1/complaints/')) {
      final parts = path.split('/');
      final c = complaints[parts[3]];
      if (c == null) return _problem(404, 'not-found', 'No such complaint');
      if (method == 'POST' && parts.length == 5 && parts[4] == 'messages') {
        final events = (c['events']! as List).cast<Map<String, Object?>>();
        events.add({
          'id': events.length + 1,
          'kind': 'player_message',
          'body': body['body'],
          'to_player': true,
          'actor': 'you',
          'at': '2026-10-26T11:00:00+03:00',
        });
        if (c['status'] == 'awaiting_player') c['status'] = 'acknowledged';
      }
      return _ok(c);
    }
    if (method == 'GET' && path.startsWith('/v1/payouts/')) {
      final p = payouts[path.split('/').last];
      return p == null ? _problem(404, 'not-found', 'No such payout') : _ok(p);
    }
    if (method == 'GET' && path.startsWith('/v1/tickets/')) {
      final id = Uri.decodeComponent(path.split('/').last);
      final t = tickets.where((t) => t['id'] == id || t['ticket_number'] == id).firstOrNull;
      return t == null ? _problem(404, 'not-found', 'No such ticket') : _ok(t);
    }
    if (method == 'GET' && path.startsWith('/v1/draws/')) {
      final parts = path.split('/');
      if (parts.length == 5 && parts[4] == 'mine') {
        return _ok({'draw_id': parts[3], 'user_id': 'user-1', 'entries': <Object>[], 'prizes': <Object>[]});
      }
      final d = draws.where((d) => d['id'] == parts[3]).firstOrNull;
      return d == null ? _problem(404, 'not-found', 'No such draw') : _ok(d);
    }
    return _problem(404, 'not-found', 'Not found');
  }

  static const _alphabet = '0123456789ABCDEFGHJKMNPQRSTVWXYZ';

  /// A ticket number the "server" draws: deterministic here, so tests and goldens are stable.
  static String numberFor(int n) {
    final chars = List.generate(12, (i) => _alphabet[(n * 7 + i * 13 + 3) % 32]).join();
    return '${chars.substring(0, 4)}-${chars.substring(4, 8)}-${chars.substring(8)}';
  }

  http.Response _buy(int quantity) {
    if (restriction != null) {
      return _problem(403, 'restricted', 'Your account is restricted');
    }
    if (!phoneVerified) {
      return _problem(
        403,
        'phone-not-verified',
        'Phone number not verified yet',
        'make your first top-up to verify it',
      );
    }
    if (quantity < 1 || quantity > 10) return _problem(400, 'invalid-quantity', 'Choose 1 to 10 tickets');
    if (ticketsToday + quantity > 50) {
      return _problem(409, 'daily-limit', 'Daily ticket limit reached', 'tickets reset at midnight Nairobi time');
    }
    final total = 50 * quantity;
    if (spendLimits['daily'] case final limit? when ticketsToday * 50 + total > limit) {
      return _problem(
        403,
        'spend-limit',
        'This purchase would go over your daily spending limit',
        'you can still spend KES ${limit - ticketsToday * 50} on tickets in this period',
      );
    }
    if (lossLimits['daily'] case final limit? when (ticketsToday * 50 - wonToday).clamp(0, 1 << 31) + total > limit) {
      return _problem(
        403,
        'loss-limit',
        'This purchase could take you over your daily loss limit',
        'you can spend KES ${limit - (ticketsToday * 50 - wonToday).clamp(0, 1 << 31)} more on tickets in this period',
      );
    }
    if (balance < total) {
      return _problem(409, 'insufficient-funds', 'Your balance is below the price of these tickets', 'top up first');
    }
    final id = 'pur-${++purchases}';
    balance -= total;
    ticketsToday += quantity;
    final bought = [
      for (var i = 0; i < quantity; i++)
        ticketJson(id: 'ticket-${tickets.length + i + 1}', number: numberFor(tickets.length + i + 1), purchase: id),
    ];
    tickets.addAll(bought);
    txs.add({
      'id': 'tx-${++_ids}',
      'kind': 'ticket',
      'amount_kes': -total,
      'reference_type': 'ticket_purchase',
      'reference_id': id,
      'created_at': '2026-10-26T10:00:00+03:00',
    });
    return _ok(purchaseJson(id: id, tickets: bought, balance: balance), 201);
  }

  int countPurchaseRequests() => requests.where((r) => r.method == 'POST' && r.url.path == '/v1/tickets').length;
}
