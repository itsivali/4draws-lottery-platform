import '../../../core/api/api_client.dart';
import '../../../core/api/api_failure.dart';
import '../../../core/api/idempotency.dart';
import '../../../core/api/parse.dart';
import '../../../core/auth/session_manager.dart';
import '../../../core/platform/device_attestation.dart';
import '../../../core/security/bot_check.dart';
import 'provider_sign_in.dart';
import 'sign_in_providers.dart';

class AuthRepository {
  const AuthRepository(
    this._api,
    this._device, {
    this._attestation = const NoDeviceAttestation(),
    this._botCheck = const NoBotCheck(),
  });

  final ApiClient _api;
  final DeviceIdentity _device;
  final DeviceAttestation _attestation;

  /// The security check shown before sign-up, sign-in and password-reset requests (Cloudflare Turnstile).
  final BotCheck _botCheck;

  /// Creates an account. A new account gives its names and national ID number (owner, 2026-10-30): stored, and verified
  /// before the first withdrawal.
  Future<Tokens> signUp({
    required String msisdn,
    required String email,
    required String password,
    required SignUpIdentity identity,
    required String idempotencyKey,
  }) => _credentials('/v1/auth/signup', msisdn, password, idempotencyKey, email: email, identity: identity);

  /// Asks for a password-reset link to be emailed. The API answers the same whether or not the address has an account.
  Future<void> forgotPassword({required String email, required String idempotencyKey}) async {
    await _api.post(
      '/v1/auth/password/forgot',
      idempotencyKey: idempotencyKey,
      authenticated: false,
      headers: await _botHeaders(),
      body: {'email': email},
    );
  }

  /// Sets a new password from the token in an emailed link.
  Future<void> resetPassword({required String token, required String password, required String idempotencyKey}) =>
      _api.post(
        '/v1/auth/password/reset',
        idempotencyKey: idempotencyKey,
        authenticated: false,
        body: {'token': token, 'new_password': password},
      );

  /// Confirms an email address from the token in an emailed link (ADR 0040); no session is needed.
  Future<void> verifyEmail({required String token, required String idempotencyKey}) =>
      _api.post('/v1/auth/email/verify', idempotencyKey: idempotencyKey, authenticated: false, body: {'token': token});

  Future<Tokens> logIn({required String msisdn, required String password, required String idempotencyKey}) =>
      _credentials('/v1/auth/login', msisdn, password, idempotencyKey);

  /// Which of Google and Apple the API offers (ADR 0020).
  Future<SignInProviders> providers() async {
    final r = await _api.get('/v1/auth/providers', authenticated: false);
    return parse(r, SignInProviders.fromJson);
  }

  /// Signs in with a Google or Apple token. An identity with no account yet fails with `sso-not-linked`: the screen
  /// then asks for a phone number and calls [signUpWithProvider] with the same token.
  Future<Tokens> signInWithProvider(ProviderToken t, {required String idempotencyKey}) =>
      _provider('/v1/auth/sso/${t.provider}', t, idempotencyKey);

  /// Creates the account for a Google or Apple identity from the player's phone number, and signs it in.
  Future<Tokens> signUpWithProvider(
    ProviderToken t, {
    required String msisdn,
    required SignUpIdentity identity,
    required String idempotencyKey,
  }) => _provider('/v1/auth/sso/${t.provider}/signup', t, idempotencyKey, msisdn: msisdn, identity: identity);

  Future<Tokens> _provider(String path, ProviderToken t, String key, {String? msisdn, SignUpIdentity? identity}) async {
    final r = await _api.post(
      path,
      idempotencyKey: key,
      authenticated: false,
      // creating an account is checked; signing in with a Google or Apple identity already proves a person
      headers: msisdn != null ? await _botHeaders() : null,
      body: {
        'id_token': t.idToken,
        'nonce': t.nonce,
        'msisdn': ?msisdn,
        ...?identity?.toJson(),
        'device': {..._device.toJson(), ...await _evidence()},
      },
    );
    return parse(r, (j) => Tokens.fromJson(j.raw));
  }

  Future<Tokens> _credentials(
    String path,
    String msisdn,
    String password,
    String key, {
    String? email,
    SignUpIdentity? identity,
  }) async {
    final r = await _api.post(
      path,
      idempotencyKey: key,
      authenticated: false,
      headers: await _botHeaders(),
      body: {
        'msisdn': msisdn,
        'email': ?email,
        ...?identity?.toJson(),
        'password': password,
        'device': {..._device.toJson(), ...await _evidence()},
      },
    );
    return parse(r, (j) => Tokens.fromJson(j.raw));
  }

  /// A fresh server challenge and the platform's token for it, or nothing (the server then records the device as
  /// unattested; whether that matters is its decision).
  Future<Map<String, Object?>> _evidence() async {
    if (!_attestation.available) return const {};
    try {
      final r = await _api.post(
        '/v1/auth/attestation/challenge',
        idempotencyKey: newIdempotencyKey(),
        authenticated: false,
      );
      final challenge = parse(r, (j) => j.str('challenge'));
      final token = await _attestation.attest(challenge);
      return token == null ? const {} : {'attestation_token': token, 'attestation_challenge': challenge};
    } on ApiFailure {
      return const {};
    }
  }

  /// The security check's token as a header, or none (no check in this build, or the person closed it).
  Future<Map<String, String>?> _botHeaders() async {
    final token = await _botCheck.token();
    return token == null ? null : {botCheckHeader: token};
  }
}

/// What a new account gives about itself (owner, 2026-10-30): the names and number on the player's national ID.
class SignUpIdentity {
  const SignUpIdentity({
    required this.firstName,
    required this.secondName,
    required this.nationalId,
    this.dateOfBirth = '',
    this.adult = false,
  });

  final String firstName;
  final String secondName;
  final String nationalId;

  /// YYYY-MM-DD; with [adult], the player's 18+ declaration, checked by the server at sign-up (ADR 0029).
  final String dateOfBirth;
  final bool adult;

  Map<String, Object?> toJson() => {
    'first_name': firstName.trim(),
    'second_name': secondName.trim(),
    'national_id': nationalId.trim(),
    'date_of_birth': dateOfBirth,
    'adult_declaration': adult,
  };
}
