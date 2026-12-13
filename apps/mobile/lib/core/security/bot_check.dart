import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../app/providers.dart';
import 'turnstile_view.dart';

/// The header the API reads the Turnstile token from (internal/platform/turnstile).
const botCheckHeader = 'X-Turnstile-Token';

/// Proof that a sign-up, sign-in or password reset comes from a person: Cloudflare Turnstile, shown just before the
/// request. [token] is null when there is no check (no site key in the build) or the person closed it; the API then
/// decides (TURNSTILE_MODE: it ignores, records, or refuses with `bot-check`).
abstract interface class BotCheck {
  Future<String?> token();
}

/// No check: builds without `TURNSTILE_SITE_KEY`, and tests.
class NoBotCheck implements BotCheck {
  const NoBotCheck();

  @override
  Future<String?> token() async => null;
}

/// Shows Cloudflare's widget in a dialog over whatever screen is open and returns its token.
class TurnstileBotCheck implements BotCheck {
  const TurnstileBotCheck({required this.page, required this.navigatorKey});

  /// The hosted widget page (web/turnstile.html) with the site key in `k`.
  final Uri page;
  final GlobalKey<NavigatorState> navigatorKey;

  @override
  Future<String?> token() async {
    final context = navigatorKey.currentContext;
    if (context == null || !context.mounted) return null;
    return showDialog<String>(
      context: context,
      barrierDismissible: false,
      builder: (_) => TurnstileDialog(page: page),
    );
  }
}

/// The dialog around the widget: it closes by itself with the token, or offers to try again.
class TurnstileDialog extends StatefulWidget {
  const TurnstileDialog({super.key, required this.page});

  final Uri page;

  @override
  State<TurnstileDialog> createState() => _TurnstileDialogState();
}

class _TurnstileDialogState extends State<TurnstileDialog> {
  var _attempt = 0;
  var _failed = false;

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      title: const Text('Quick security check'),
      content: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Text('This keeps automated sign-ins out of 4draws. It usually finishes by itself.'),
          const SizedBox(height: 12),
          SizedBox(
            width: 320,
            height: 72,
            child: TurnstileView(
              key: ValueKey(_attempt),
              page: widget.page,
              onToken: (t) {
                if (mounted) Navigator.of(context).pop(t);
              },
              onError: (_) {
                if (mounted) setState(() => _failed = true);
              },
            ),
          ),
          if (_failed) const Text('The check did not finish. Try again.'),
        ],
      ),
      actions: [
        TextButton(onPressed: () => Navigator.of(context).pop(), child: const Text('Cancel')),
        if (_failed)
          TextButton(
            onPressed: () => setState(() {
              _failed = false;
              _attempt++;
            }),
            child: const Text('Try again'),
          ),
      ],
    );
  }
}

/// The navigator the check's dialog opens on (the router's own).
final rootNavigatorKeyProvider = Provider<GlobalKey<NavigatorState>>((ref) => GlobalKey<NavigatorState>());

final botCheckProvider = Provider<BotCheck>((ref) {
  final config = ref.watch(appConfigProvider);
  final key = config.turnstileSiteKey;
  if (key == null) return const NoBotCheck();
  // the web app renders the widget in its own page (it only reads `k`); the phone apps open the public site's page
  final base = kIsWeb ? Uri.base : (config.siteUrl ?? Uri.parse('https://4draws.co.ke'));
  return TurnstileBotCheck(
    page: base.resolve('/turnstile.html').replace(queryParameters: {'k': key}),
    navigatorKey: ref.watch(rootNavigatorKeyProvider),
  );
});
