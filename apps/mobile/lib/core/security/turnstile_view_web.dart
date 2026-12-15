import 'dart:async';
import 'dart:js_interop';
import 'dart:js_interop_unsafe';
import 'dart:ui_web' as ui_web;

import 'package:flutter/material.dart';
import 'package:web/web.dart' as web;

/// The widget rendered straight into the web app's page (no frame of our own: the app's pages may not be framed, by
/// their Content-Security-Policy). Cloudflare's script loads once, on first use; the site key is the page's `k`.
class TurnstileView extends StatefulWidget {
  const TurnstileView({super.key, required this.page, required this.onToken, required this.onError});

  final Uri page;
  final ValueChanged<String> onToken;
  final ValueChanged<String> onError;

  @override
  State<TurnstileView> createState() => _TurnstileViewState();
}

const _script = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit';

@JS('turnstile')
external _Turnstile? get _turnstile;

extension type _Turnstile._(JSObject _) implements JSObject {
  external JSString render(web.HTMLElement container, JSObject options);
  external void remove(JSString id);
}

Completer<void>? _loading;

/// Loads Cloudflare's script once and waits until `window.turnstile` is there.
Future<void> _load() {
  if (_turnstile != null) return Future.value();
  final running = _loading;
  if (running != null) return running.future;
  final done = _loading = Completer<void>();
  final s = web.HTMLScriptElement()
    ..src = _script
    ..async = true;
  s.onload = ((web.Event _) => done.complete()).toJS;
  s.onerror = ((web.Event _) {
    _loading = null;
    done.completeError(StateError('the security check did not load'));
  }).toJS;
  web.document.head!.append(s);
  return done.future;
}

class _TurnstileViewState extends State<TurnstileView> {
  static var _count = 0;
  late final String _viewType = 'turnstile-${_count++}';
  final web.HTMLDivElement _box = web.HTMLDivElement();
  JSString? _id;

  @override
  void initState() {
    super.initState();
    _box.style
      ..width = '100%'
      ..height = '100%';
    ui_web.platformViewRegistry.registerViewFactory(_viewType, (int _) => _box);
    unawaited(_render());
  }

  Future<void> _render() async {
    final key = widget.page.queryParameters['k'];
    if (key == null || key.isEmpty) return widget.onError('no-site-key');
    try {
      await _load();
    } on Object {
      if (mounted) widget.onError('load');
      return;
    }
    // once the box is in the page
    await WidgetsBinding.instance.endOfFrame;
    final t = _turnstile;
    if (!mounted || t == null) return;
    final options = JSObject()
      ..setProperty('sitekey'.toJS, key.toJS)
      ..setProperty('theme'.toJS, 'light'.toJS)
      ..setProperty('callback'.toJS, ((JSString token) => widget.onToken(token.toDart)).toJS)
      ..setProperty('expired-callback'.toJS, (() => widget.onError('expired')).toJS)
      ..setProperty(
        'error-callback'.toJS,
        ((JSAny? code) {
          widget.onError('error');
          return true.toJS;
        }).toJS,
      );
    _id = t.render(_box, options);
  }

  @override
  void dispose() {
    final id = _id;
    if (id != null) _turnstile?.remove(id);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => HtmlElementView(viewType: _viewType);
}
