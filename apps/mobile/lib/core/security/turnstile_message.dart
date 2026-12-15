import 'dart:convert';

/// What web/turnstile.js hands back: `{turnstile: token}` or `{turnstileError: reason}`.
sealed class TurnstileMessage {
  const TurnstileMessage();

  /// Reads a message (a map, or its JSON text); null for anything else.
  static TurnstileMessage? parse(Object? data) {
    Object? m = data;
    if (m is String) {
      try {
        m = jsonDecode(m);
      } on FormatException {
        return null;
      }
    }
    if (m is! Map) return null;
    final token = m['turnstile'];
    if (token is String && token.isNotEmpty) return TurnstileToken(token);
    final error = m['turnstileError'];
    if (error is String) return TurnstileError(error);
    return null;
  }
}

class TurnstileToken extends TurnstileMessage {
  const TurnstileToken(this.token);
  final String token;
}

class TurnstileError extends TurnstileMessage {
  const TurnstileError(this.reason);
  final String reason;
}
