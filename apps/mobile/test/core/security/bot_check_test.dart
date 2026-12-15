import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:lottery_mobile/core/api/api_client.dart';
import 'package:lottery_mobile/core/auth/session_manager.dart';
import 'package:lottery_mobile/core/security/bot_check.dart';
import 'package:lottery_mobile/core/security/turnstile_message.dart';
import 'package:lottery_mobile/features/auth/data/auth_repository.dart';
import 'package:lottery_mobile/features/auth/data/provider_sign_in.dart';

class NoTokens implements AccessTokenSource {
  @override
  Future<String?> accessToken() async => null;
  @override
  Future<String?> refreshAfterRejection(String rejected) async => null;
}

class FakeBotCheck implements BotCheck {
  var asked = 0;
  @override
  Future<String?> token() async => 'tok-${++asked}';
}

final tokens = {'access_token': 'a', 'refresh_token': 'r', 'expires_at': '2026-10-26T12:00:00Z'};

void main() {
  late List<http.Request> seen;
  late FakeBotCheck check;
  late AuthRepository repo;

  setUp(() {
    seen = [];
    check = FakeBotCheck();
    final api = ApiClient(
      baseUrl: Uri.parse('https://api.test'),
      http: MockClient((r) async {
        seen.add(r);
        return http.Response(jsonEncode(tokens), 200);
      }),
      tokens: NoTokens(),
    );
    repo = AuthRepository(
      api,
      const DeviceIdentity(platform: 'web', fingerprint: 'fp'),
      botCheck: check,
    );
  });

  test('sign-in, sign-up and a forgotten password each carry a fresh security-check token', () async {
    await repo.logIn(msisdn: '0712345678', password: 'pw-pw-pw-pw', idempotencyKey: 'k1');
    await repo.signUp(
      msisdn: '0712345678',
      email: 'a@b.test',
      password: 'pw-pw-pw-pw',
      identity: const SignUpIdentity(
        firstName: 'Amina',
        secondName: 'Otieno',
        nationalId: '24681357',
        dateOfBirth: '1990-05-17',
        adult: true,
      ),
      idempotencyKey: 'k2',
    );
    await repo.forgotPassword(email: 'a@b.test', idempotencyKey: 'k3');
    expect(seen.map((r) => r.headers[botCheckHeader]), ['tok-1', 'tok-2', 'tok-3']);
  });

  test('signing in with Google or Apple is not checked; creating an account with one is', () async {
    const t = ProviderToken(provider: 'google', idToken: 'id', nonce: 'n');
    await repo.signInWithProvider(t, idempotencyKey: 'k1');
    expect(seen.single.headers.containsKey(botCheckHeader), isFalse);
    await repo.signUpWithProvider(
      t,
      msisdn: '0712345678',
      identity: const SignUpIdentity(
        firstName: 'Amina',
        secondName: 'Otieno',
        nationalId: '24681357',
        dateOfBirth: '1990-05-17',
        adult: true,
      ),
      idempotencyKey: 'k2',
    );
    expect(seen.last.headers[botCheckHeader], 'tok-1');
  });

  test('without a site key nothing is shown and no header is sent', () async {
    expect(await const NoBotCheck().token(), isNull);
  });

  group('the widget page messages', () {
    test('a token, as a map or as JSON text', () {
      expect((TurnstileMessage.parse({'turnstile': 'abc'})! as TurnstileToken).token, 'abc');
      expect((TurnstileMessage.parse('{"turnstile":"abc"}')! as TurnstileToken).token, 'abc');
    });
    test('an error', () {
      expect((TurnstileMessage.parse({'turnstileError': 'expired'})! as TurnstileError).reason, 'expired');
    });
    test('anything else is ignored', () {
      for (final m in <Object?>[
        null,
        'not json',
        42,
        <String, Object?>{},
        {'turnstile': ''},
        {'other': 'x'},
      ]) {
        expect(TurnstileMessage.parse(m), isNull, reason: '$m');
      }
    });
  });
}
