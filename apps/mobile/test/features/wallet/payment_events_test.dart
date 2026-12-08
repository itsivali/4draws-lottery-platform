import 'dart:async';
import 'dart:convert';

import 'package:fake_async/fake_async.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:lottery_mobile/core/api/api_failure.dart';
import 'package:lottery_mobile/core/api/sse.dart';
import 'package:lottery_mobile/features/wallet/application/payment_events.dart';
import 'package:lottery_mobile/features/wallet/domain/wallet_models.dart';

import '../../support/fixtures.dart';

/// A stand-in server: each open() takes the next answer (a stream controller, or a failure to throw).
class FakeServer {
  final answers = <Object>[];
  final opened = <StreamController<SseEvent>>[];
  void Function()? activity;

  Future<Stream<SseEvent>> open(void Function() onActivity) async {
    activity = onActivity;
    final a = answers.isEmpty ? StreamController<SseEvent>() : answers.removeAt(0);
    if (a is! StreamController<SseEvent>) throw a;
    opened.add(a);
    return a.stream;
  }

  StreamController<SseEvent> get last => opened.last;

  void send(String event, [Object data = const {}]) {
    activity?.call();
    last.add(SseEvent(event, jsonEncode(data)));
  }

  void ping() => activity?.call();
}

void main() {
  late FakeServer server;
  PaymentEvents events() => PaymentEvents(open: server.open, random: () => 0);

  setUp(() => server = FakeServer());

  test('the stream opens only while held, and closes when released', () {
    fakeAsync((async) {
      final e = events();
      async.flushMicrotasks();
      expect(e.connects, 0, reason: 'nothing asked for it');
      final release = e.hold();
      async.flushMicrotasks();
      expect(e.connects, 1);
      final second = e.hold();
      async.flushMicrotasks();
      expect(e.connects, 1, reason: 'one stream however many hold it');
      release();
      second();
      async.flushMicrotasks();
      expect(server.last.hasListener, isFalse);
      e.dispose();
    });
  });

  test('payments arrive as top-ups; live from ready until the stream ends', () {
    fakeAsync((async) {
      final e = events();
      final got = <TopUp>[];
      e.updates.listen(got.add);
      e.hold();
      async.flushMicrotasks();
      expect(e.live.value, isFalse);
      server.send('payment', topUpJson(id: 'p-1'));
      server.send('ready');
      server.send('payment', topUpJson(id: 'p-1', status: 'credited', confirmed: 500));
      server.last.add(const SseEvent('payment', '{not json'));
      async.flushMicrotasks();
      expect(e.live.value, isTrue);
      expect(got.map((t) => t.status), [
        TopUpStatus.pending,
        TopUpStatus.credited,
      ], reason: 'a malformed event is skipped');
      expect(e.latest('p-1')!.status, TopUpStatus.credited);
      unawaited(server.last.close());
      async.flushMicrotasks();
      expect(e.live.value, isFalse);
      e.dispose();
    });
  });

  test('a lost stream is reopened with growing waits, reset by a good connection', () {
    fakeAsync((async) {
      final e = events();
      server.answers.addAll([const NetworkFailure(), const NetworkFailure()]);
      e.hold();
      async.flushMicrotasks();
      expect(e.connects, 1);
      async.elapse(const Duration(milliseconds: 999));
      expect(e.connects, 1);
      async.elapse(const Duration(milliseconds: 1));
      expect(e.connects, 2, reason: 'after 1 s');
      async.elapse(const Duration(milliseconds: 1999));
      expect(e.connects, 2);
      async.elapse(const Duration(milliseconds: 1));
      expect(e.connects, 3, reason: 'after 2 s more');
      server.send('ready');
      server.last.addError(Exception('reset'));
      async.flushMicrotasks();
      async.elapse(const Duration(seconds: 1));
      expect(e.connects, 4, reason: 'a connection that worked resets the backoff');
      e.dispose();
    });
  });

  test("the server's Retry-After is honoured", () {
    fakeAsync((async) {
      final e = events();
      server.answers.add(
        const ProblemFailure(status: 429, slug: 'too-many-streams', title: 'x', retryAfter: Duration(seconds: 30)),
      );
      e.hold();
      async.flushMicrotasks();
      async.elapse(const Duration(seconds: 29));
      expect(e.connects, 1);
      async.elapse(const Duration(seconds: 1));
      expect(e.connects, 2);
      e.dispose();
    });
  });

  test('expired after a working stream reconnects at once; an instant expiry backs off', () {
    fakeAsync((async) {
      final e = events();
      e.hold();
      async.flushMicrotasks();
      server.send('ready');
      for (var i = 0; i < 10; i++) {
        server.ping();
      }
      server.send('expired');
      async.flushMicrotasks();
      expect(e.connects, 2, reason: 'a fresh token, straight away');
      server.send('expired');
      async.flushMicrotasks();
      expect(e.connects, 2, reason: 'refused at once again: do not spin');
      async.elapse(const Duration(seconds: 1));
      expect(e.connects, 3);
      e.dispose();
    });
  });

  test('a stream silent past the idle limit is treated as dead and reopened', () {
    fakeAsync((async) {
      final e = events();
      e.hold();
      async.flushMicrotasks();
      server.send('ready');
      async.elapse(const Duration(seconds: 60));
      server.ping(); // a heartbeat keeps it alive
      async.elapse(const Duration(seconds: 60));
      expect(e.connects, 1);
      async.elapse(const Duration(seconds: 11));
      expect(e.live.value, isFalse);
      async.elapse(const Duration(seconds: 1));
      expect(e.connects, 2);
      e.dispose();
    });
  });

  test('a signed-out session stops the stream; pause closes it and resume reopens it', () {
    fakeAsync((async) {
      final e = events();
      server.answers.add(const SessionEndedFailure());
      e.hold();
      async.flushMicrotasks();
      async.elapse(const Duration(minutes: 5));
      expect(e.connects, 1, reason: 'no retries without a session');
      e.resume();
      async.flushMicrotasks();
      expect(e.connects, 2);
      e.pause();
      async.flushMicrotasks();
      expect(server.last.hasListener, isFalse);
      async.elapse(const Duration(minutes: 5));
      expect(e.connects, 2, reason: 'nothing in the background');
      e.resume();
      async.flushMicrotasks();
      expect(e.connects, 3);
      e.dispose();
    });
  });
}
