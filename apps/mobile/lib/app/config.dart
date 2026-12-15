import 'package:flutter/foundation.dart';

/// Build-time configuration. Nothing secret lives here: the app holds no credentials, only where the API is.
///
///     flutter run --dart-define=API_BASE_URL=http://localhost:8080
///     flutter build web --dart-define=API_BASE_URL=https://lottery-api.example
class AppConfig {
  const AppConfig({required this.apiBaseUrl, this.siteUrl, this.turnstileSiteKey});

  /// Reads `API_BASE_URL`. Debug builds default to the local stack; release builds must name the server (no default
  /// production URL is compiled in), and plain http is refused outside localhost. The player apps carry no address of
  /// the staff back office, so their code never points anyone at it.
  static AppConfig? fromEnvironment() {
    const raw = String.fromEnvironment('API_BASE_URL');
    final api = secureUrl(raw.isEmpty && kDebugMode ? 'http://localhost:8080' : raw);
    if (api == null) return null;
    const site = String.fromEnvironment('SITE_URL');
    const turnstile = String.fromEnvironment('TURNSTILE_SITE_KEY');
    return AppConfig(apiBaseUrl: api, siteUrl: secureUrl(site), turnstileSiteKey: turnstile.isEmpty ? null : turnstile);
  }

  /// A web address the app may point at: https, or http on a local host; null otherwise.
  static Uri? secureUrl(String value) {
    final uri = Uri.tryParse(value);
    if (uri == null || !uri.hasAuthority) return null;
    final local = uri.host == 'localhost' || uri.host == '127.0.0.1' || uri.host == '10.0.2.2';
    if (uri.scheme != 'https' && !(uri.scheme == 'http' && local)) return null;
    return uri;
  }

  final Uri apiBaseUrl;

  /// Cloudflare Turnstile's site key (`TURNSTILE_SITE_KEY`, public): with it, sign-up, sign-in and password resets
  /// show the security check first; without it they do not.
  final String? turnstileSiteKey;

  /// The public site with the privacy policy, terms, responsible gambling and account deletion pages (`SITE_URL`);
  /// 4draws.co.ke when the build names none.
  final Uri? siteUrl;

  static final _defaultSite = Uri.parse('https://4draws.co.ke');

  /// The address of a public page, such as `privacy` (S8: apps/mobile/web/`page`/).
  Uri page(String slug) => (siteUrl ?? _defaultSite).resolve('/$slug/');
}
