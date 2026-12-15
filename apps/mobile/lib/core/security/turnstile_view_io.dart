import 'package:flutter/material.dart';
import 'package:webview_flutter/webview_flutter.dart';

import 'turnstile_message.dart';

/// The widget page in a web view (Android and iOS). It may load only the page's own site at the top level; Cloudflare's
/// challenge runs in frames inside it.
class TurnstileView extends StatefulWidget {
  const TurnstileView({super.key, required this.page, required this.onToken, required this.onError});

  final Uri page;
  final ValueChanged<String> onToken;
  final ValueChanged<String> onError;

  @override
  State<TurnstileView> createState() => _TurnstileViewState();
}

class _TurnstileViewState extends State<TurnstileView> {
  late final WebViewController _controller = WebViewController()
    ..setJavaScriptMode(JavaScriptMode.unrestricted)
    ..setBackgroundColor(const Color(0x00000000))
    ..addJavaScriptChannel('TurnstileChannel', onMessageReceived: (m) => _handle(m.message))
    ..setNavigationDelegate(
      NavigationDelegate(
        onNavigationRequest: (r) {
          final uri = Uri.tryParse(r.url);
          final ours = uri != null && uri.scheme == widget.page.scheme && uri.host == widget.page.host;
          return !r.isMainFrame || ours ? NavigationDecision.navigate : NavigationDecision.prevent;
        },
        onWebResourceError: (e) {
          if (e.isForMainFrame ?? true) widget.onError('load');
        },
      ),
    )
    ..loadRequest(widget.page);

  void _handle(String text) {
    switch (TurnstileMessage.parse(text)) {
      case TurnstileToken(:final token):
        widget.onToken(token);
      case TurnstileError(:final reason):
        widget.onError(reason);
      case null:
        break;
    }
  }

  @override
  Widget build(BuildContext context) => WebViewWidget(controller: _controller);
}
