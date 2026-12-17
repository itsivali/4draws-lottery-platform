import '../../../core/api/api_client.dart';
import '../../../core/api/parse.dart';
import '../domain/account_models.dart';

class AccountRepository {
  const AccountRepository(this._api);

  final ApiClient _api;

  Future<Account> account() async => parse(await _api.get('/v1/account'), Account.fromJson);

  Future<KycStatus> kyc() async => parse(await _api.get('/v1/kyc'), (j) => kycStatusFrom(j.str('status')));

  /// The names and ID number the player gave at sign-up, to start the verification from (null for older accounts).
  Future<DeclaredIdentity?> declaredIdentity() async => parse(
    await _api.get('/v1/kyc'),
    (j) => switch (j.objectOrNull('declared')) {
      final d? => DeclaredIdentity(
        firstName: d.str('first_name'),
        secondName: d.str('second_name'),
        nationalId: d.str('national_id'),
      ),
      null => null,
    },
  );

  /// Submits the ID for verification. No date of birth is asked (owner, 2026-10-30): the M-Pesa line is registered to
  /// an adult against their ID, so staff check the name against the ID number.
  Future<KycStatus> submitKyc({
    required String nationalId,
    required String fullName,
    required String idempotencyKey,
  }) async {
    final r = await _api.post(
      '/v1/kyc',
      idempotencyKey: idempotencyKey,
      body: {'national_id': nationalId, 'full_name': fullName},
    );
    return parse(r, (j) => kycStatusFrom(j.str('status')));
  }

  Future<LimitSets> limits() async => parse(await _api.get('/v1/rg/limits'), limitsFromJson);

  /// Sets a deposit limit, or a spending or loss limit on tickets.
  Future<void> setLimit({
    required String period,
    required int amountKes,
    required String idempotencyKey,
    LimitKind kind = LimitKind.deposit,
  }) => _api.put(
    '/v1/rg/limits',
    idempotencyKey: idempotencyKey,
    body: {'kind': kind.wire, 'period': period, 'amount_kes': amountKes},
  );

  /// Sets the daily play-time limit, in minutes (a lower one applies at once, a higher one after the cooling-off).
  Future<void> setSessionLimit({required int minutes, required String idempotencyKey}) => _api.put(
    '/v1/rg/limits',
    idempotencyKey: idempotencyKey,
    body: {'kind': 'session', 'period': 'daily', 'minutes': minutes},
  );

  /// How often the app reminds the player; with [since], what the session since then spent and won.
  Future<RealityCheck> realityCheck({DateTime? since}) async => parse(
    await _api.get('/v1/rg/reality-check', query: {if (since != null) 'since': since.toUtc().toIso8601String()}),
    RealityCheck.fromJson,
  );

  Future<void> setRealityCheck({required int minutes, required String idempotencyKey}) =>
      _api.put('/v1/rg/reality-check', idempotencyKey: idempotencyKey, body: {'interval_minutes': minutes});

  Future<void> startTimeout({required String duration, required String idempotencyKey}) =>
      _api.post('/v1/rg/timeout', idempotencyKey: idempotencyKey, body: {'duration': duration});

  Future<void> selfExclude({required String term, required String idempotencyKey}) =>
      _api.post('/v1/rg/self-exclusion', idempotencyKey: idempotencyKey, body: {'term': term});

  Future<void> changePassword({required String current, required String next, required String idempotencyKey}) =>
      _api.post(
        '/v1/auth/password/change',
        idempotencyKey: idempotencyKey,
        body: {'current_password': current, 'new_password': next},
      );

  /// Sets a first password on an account that signs in with Google or Apple only (ADR 0035): allowed within ten
  /// minutes of signing in.
  Future<void> setPassword({required String next, required String idempotencyKey}) =>
      _api.post('/v1/auth/password/set', idempotencyKey: idempotencyKey, body: {'new_password': next});

  /// Changes or adds the email address; an account with a password gives it.
  Future<void> setEmail({required String email, required String currentPassword, required String idempotencyKey}) =>
      _api.put(
        '/v1/account/email',
        idempotencyKey: idempotencyKey,
        body: {'email': email, 'current_password': currentPassword},
      );

  /// Emails the link that confirms the address on the account again (ADR 0040).
  Future<void> sendEmailVerification({required String idempotencyKey}) =>
      _api.post('/v1/account/email/verification', idempotencyKey: idempotencyKey);

  /// Gives the names and ID number of an account that gave none at sign-up (owner, 2026-10-31): once, and only until
  /// an identity submission exists (409 `identity-declared` / `kyc-state`).
  Future<void> declareIdentity({
    required String firstName,
    required String secondName,
    required String nationalId,
    required String idempotencyKey,
  }) => _api.post(
    '/v1/account/identity',
    idempotencyKey: idempotencyKey,
    body: {'first_name': firstName, 'second_name': secondName, 'national_id': nationalId},
  );

  /// The devices signed in to the account, newest first, this one marked.
  Future<List<DeviceSession>> sessions() async =>
      parse(await _api.get('/v1/account/sessions'), (j) => j.list('sessions', DeviceSession.fromJson));

  /// Signs every other device out; this one stays signed in.
  Future<void> signOutOtherDevices({required String idempotencyKey}) =>
      _api.post('/v1/account/sessions/revoke-others', idempotencyKey: idempotencyKey);

  Future<SignInMethods> signIns() async => parse(await _api.get('/v1/account/sign-ins'), SignInMethods.fromJson);

  Future<DateTime> requestClosure({required String idempotencyKey}) async => parse(
    await _api.post('/v1/account/closure', idempotencyKey: idempotencyKey),
    (j) => j.instant('closure_requested_at'),
  );

  /// Asks for a copy of the player's data to be emailed to them (ADR 0038); returns the address it went to, masked.
  Future<String> requestDataCopy({required String idempotencyKey}) async =>
      parse(await _api.post('/v1/account/data-export', idempotencyKey: idempotencyKey), (j) => j.str('sent_to'));
}
