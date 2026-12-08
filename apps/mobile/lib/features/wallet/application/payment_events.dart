import 'dart:async';
import 'dart:convert';
import 'dart:math';

import 'package:flutter/foundation.dart';

import '../../../core/api/api_failure.dart';
import '../../../core/api/json.dart';
import '../../../core/api/sse.dart';
import '../domain/wallet_models.dart';

/// The player's live payment stream (GET /v1/payments/events, server-sent events), held open only while something
/// needs it (a top-up being followed). Each `payment` event carries a whole top-up as the server holds it; the stream
/// opens with a snapshot of the recent ones, so whatever was missed while it was closed arrives on reconnection.
///
/// It is an accelerator, never the source of truth: a top-up still settles by polling when the stream is down, and an
/// event is only ever what GET /v1/payments/{id} would have answered. Delivery is at most once per connection.
///
/// Reconnection: at once after the server's `expired` (the access token ran out; a fresh one is used), with backoff
/// and jitter after a failure (1 s doubling to a minute, never sooner than the server's Retry-After), and when the
/// stream falls silent past [idleLimit] (the server writes a heartbeat every 25 s; Render and proxies cut idle
/// connections, and a deploy closes them). The server allows 60 connections an hour per player; this stays well
/// inside it.
class PaymentEvents {
  PaymentEvents({
    required this.open,
    this.idleLimit = const Duration(seconds: 70),
    this.maxBackoff = const Duration(minutes: 1),
    double Function()? random,
  }) : _random = random ?? Random().nextDouble;

  /// Opens the stream; [onActivity] is called for every line read (heartbeats included).
  final Future<Stream<SseEvent>> Function(void Function() onActivity) open;
  final Duration idleLimit;
  final Duration maxBackoff;
  final double Function() _random;

  /// True between the server's `ready` and the stream ending: polling can slow down.
  final live = ValueNotifier(false);

  final _updates = StreamController<TopUp>.broadcast();
  final _latest = <String, TopUp>{};

  /// Every top-up the server sends, as it sends it.
  Stream<TopUp> get updates => _updates.stream;

  /// The latest state the stream reported for [id] (null when it has not mentioned it).
  TopUp? latest(String id) => _latest[id];

  int _holds = 0;
  bool _paused = false;
  bool _disposed = false;
  bool _connecting = false;
  StreamSubscription<SseEvent>? _sub; // ignore: cancel_subscriptions (cancelled in _drop)
  Timer? _retry;
  Timer? _idle;
  int _failures = 0;
  int _lines = 0; // lines read on the current connection

  /// How many connections were opened (tests and diagnostics).
  int connects = 0;

  /// Asks for the stream to be open until the returned function is called.
  VoidCallback hold() {
    _holds++;
    _ensure();
    var released = false;
    return () {
      if (released) return;
      released = true;
      _holds--;
      if (_holds == 0) _close();
    };
  }

  /// The app went to the background: the operating system would cut the connection anyway.
  void pause() {
    _paused = true;
    _close();
  }

  /// Back in the foreground: reconnect at once if the stream is wanted (its snapshot catches up).
  void resume() {
    _paused = false;
    _failures = 0;
    _retry?.cancel();
    _ensure();
  }

  bool get _wanted => _holds > 0 && !_paused && !_disposed;

  void _ensure() {
    if (!_wanted || _connecting || _sub != null || (_retry?.isActive ?? false)) return;
    unawaited(_connect());
  }

  Future<void> _connect() async {
    _connecting = true;
    connects++;
    _lines = 0;
    Stream<SseEvent> stream;
    try {
      stream = await open(_activity);
    } on SessionEndedFailure {
      _connecting = false;
      _stop(); // signed out: nothing to stream until the app asks again
      return;
    } on ProblemFailure catch (f) {
      _connecting = false;
      _schedule(f.retryAfter);
      return;
    } on Object {
      _connecting = false;
      _schedule(null);
      return;
    }
    _connecting = false;
    if (!_wanted) {
      unawaited(stream.listen(null).cancel());
      return;
    }
    _activity();
    _sub = stream.listen(_onEvent, onError: (Object _) => _lost(), onDone: _lost, cancelOnError: true);
  }

  void _activity() {
    _lines++;
    _idle?.cancel();
    _idle = Timer(idleLimit, _lost); // silent too long: the connection is dead even if nobody said so
  }

  void _onEvent(SseEvent e) {
    switch (e.event) {
      case 'ready':
        _failures = 0;
        live.value = true;
      case 'payment':
        final TopUp t;
        try {
          t = TopUp.fromJson(JsonObject(jsonDecode(e.data) as Map<String, Object?>));
        } on Object {
          return; // a malformed event is skipped; polling still has the truth
        }
        _latest[t.id] = t;
        _updates.add(t);
      case 'expired':
        // the access token ran out: reconnect with a fresh one at once, unless the stream barely lived (then back
        // off, so a token the server keeps refusing cannot spin)
        final lived = _lines > 6;
        _drop();
        if (lived) {
          _ensure();
        } else {
          _schedule(null);
        }
    }
  }

  void _lost() {
    if (_sub == null) return;
    _drop();
    _schedule(null);
  }

  void _drop() {
    _idle?.cancel();
    final s = _sub;
    _sub = null;
    live.value = false;
    if (s != null) unawaited(s.cancel());
  }

  void _schedule(Duration? retryAfter) {
    if (!_wanted) return;
    _failures++;
    var wait = Duration(seconds: 1 << min(_failures - 1, 6));
    if (wait > maxBackoff) wait = maxBackoff;
    wait -= Duration(milliseconds: (wait.inMilliseconds * 0.3 * _random()).round()); // spread, never later
    if (retryAfter != null && retryAfter > wait) wait = retryAfter;
    _retry?.cancel();
    _retry = Timer(wait, () {
      _retry = null;
      _ensure();
    });
  }

  void _close() {
    _retry?.cancel();
    _retry = null;
    _drop();
  }

  void _stop() {
    _close();
    _failures = 0;
  }

  void dispose() {
    _disposed = true;
    _close();
    unawaited(_updates.close());
    live.dispose();
  }
}
