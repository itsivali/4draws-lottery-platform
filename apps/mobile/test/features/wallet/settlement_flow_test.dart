import 'dart:async';

import 'package:fake_async/fake_async.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:lottery_mobile/core/api/api_failure.dart';
import 'package:lottery_mobile/core/api/json.dart';
import 'package:lottery_mobile/features/wallet/application/settlement_flow.dart';
import 'package:lottery_mobile/features/wallet/domain/wallet_models.dart';

import '../../support/fixtures.dart';

TopUp topUp(String status, {int? confirmed}) =>
    TopUp.fromJson(JsonObject(topUpJson(status: status, confirmed: confirmed)));

void main() {
  late List<String> sendKeys;
  late List<Object> sendAnswers; // TopUp or ApiFailure, in order
  late List<Object> statusAnswers;
  late int fetches;

  SettlementFlow<TopUp> flow() => SettlementFlow<TopUp>(
    send: (key) async {
      sendKeys.add(key);
      final a = sendAnswers.removeAt(0);
      if (a is ApiFailure) throw a;
      return a as TopUp;
    },
    fetch: (id) async {
      fetches++;
      final a = statusAnswers.isEmpty ? topUp('pending') : statusAnswers.removeAt(0);
      if (a is ApiFailure) throw a;
      return a as TopUp;
    },
    idOf: (t) => t.id,
    settled: (t) => t.status.settled,
  );

  setUp(() {
    sendKeys = [];
    sendAnswers = [];
    statusAnswers = [];
    fetches = 0;
  });

  test('an unconfirmed top-up is settled: the server has given up, so polling stops', () {
    fakeAsync((async) {
      final f = flow();
      sendAnswers.add(topUp('pending'));
      statusAnswers.addAll([topUp('pending'), topUp('unconfirmed')]);
      f.submit();
      async.flushMicrotasks();
      async.elapse(const Duration(seconds: 6));
      expect(f.state.value.stage, SettlementStage.settled);
      expect(f.state.value.item!.status, TopUpStatus.unconfirmed);
      final n = fetches;
      async.elapse(const Duration(minutes: 5));
      expect(fetches, n);
      f.dispose();
    });
  });

  test('a top-up is pending until the server says credited; nothing is assumed from time passing', () {
    fakeAsync((async) {
      final f = flow();
      sendAnswers.add(topUp('pending'));
      statusAnswers.addAll([topUp('pending'), topUp('pending'), topUp('credited', confirmed: 500)]);
      f.submit();
      async.flushMicrotasks();
      expect(f.state.value.stage, SettlementStage.waiting);
      expect(f.state.value.item!.status, TopUpStatus.pending);
      async.elapse(const Duration(seconds: 2));
      expect(f.state.value.stage, SettlementStage.waiting);
      async.elapse(const Duration(seconds: 10));
      expect(f.state.value.stage, SettlementStage.settled);
      expect(f.state.value.item!.status, TopUpStatus.credited);
      final n = fetches;
      async.elapse(const Duration(minutes: 5));
      expect(fetches, n, reason: 'polling stops once settled');
      f.dispose();
    });
  });

  test('polling is bounded: after a few minutes it stops and says it is still waiting', () {
    fakeAsync((async) {
      final f = flow();
      sendAnswers.add(topUp('pending'));
      f.submit();
      async.elapse(const Duration(minutes: 10));
      expect(f.state.value.stage, SettlementStage.stillWaiting);
      expect(fetches, lessThanOrEqualTo(20), reason: 'no tight loop');
      final n = fetches;
      async.elapse(const Duration(hours: 1));
      expect(fetches, n);
      statusAnswers.add(topUp('failed'));
      f.refresh();
      async.flushMicrotasks();
      expect(f.state.value.stage, SettlementStage.settled);
      expect(f.state.value.item!.status, TopUpStatus.failed);
      f.dispose();
    });
  });

  test('a lost answer to the request is retried with the same key, then left for the player to check', () {
    fakeAsync((async) {
      final f = flow();
      sendAnswers.addAll([
        const NetworkFailure(timedOut: true),
        const NetworkFailure(),
        const NetworkFailure(),
        const NetworkFailure(),
      ]);
      f.submit();
      async.elapse(const Duration(minutes: 1));
      expect(f.state.value.stage, SettlementStage.sendUncertain);
      expect(sendKeys.toSet(), hasLength(1), reason: 'a retried key is replayed by the API, never a second payment');
      sendAnswers.add(topUp('pending'));
      f.checkSend();
      async.flushMicrotasks();
      expect(f.state.value.stage, SettlementStage.waiting);
      expect(sendKeys.toSet(), hasLength(1));
      f.dispose();
    });
  });

  test('a refusal is final and nothing is polled', () {
    fakeAsync((async) {
      final f = flow();
      sendAnswers.add(
        const ProblemFailure(
          status: 403,
          slug: 'deposit-limit',
          title: 'This top-up would exceed your daily deposit limit',
        ),
      );
      f.submit();
      async.elapse(const Duration(minutes: 1));
      expect(f.state.value.stage, SettlementStage.refused);
      expect((f.state.value.failure! as ProblemFailure).slug, 'deposit-limit');
      expect(fetches, 0);
      f.dispose();
    });
  });

  test('a second submit while one is in flight is ignored', () {
    fakeAsync((async) {
      final f = flow();
      sendAnswers.add(topUp('pending'));
      f.submit();
      f.submit();
      async.flushMicrotasks();
      expect(sendKeys, hasLength(1));
      f.submit();
      async.flushMicrotasks();
      expect(sendKeys, hasLength(1), reason: 'never start a second payment while the first is unresolved');
      f.dispose();
    });
  });

  test('the same status arriving again does not count as a change', () {
    fakeAsync((async) {
      final f = flow();
      sendAnswers.add(topUp('pending'));
      statusAnswers.addAll([topUp('credited', confirmed: 500), topUp('credited', confirmed: 500)]);
      var settledEvents = 0;
      f.onSettled = (_) => settledEvents++;
      f.submit();
      async.elapse(const Duration(seconds: 30));
      f.refresh();
      async.flushMicrotasks();
      expect(settledEvents, 1);
      f.dispose();
    });
  });

  test('a network error while following the status keeps following, not failing', () {
    fakeAsync((async) {
      final f = flow();
      sendAnswers.add(topUp('pending'));
      statusAnswers.addAll([const NetworkFailure(), topUp('credited', confirmed: 500)]);
      f.submit();
      async.elapse(const Duration(seconds: 10));
      expect(f.state.value.stage, SettlementStage.settled);
      f.dispose();
    });
  });

  test('tracking an existing pending item (after a restart) resumes polling', () {
    fakeAsync((async) {
      final f = flow();
      statusAnswers.add(topUp('credited', confirmed: 500));
      f.track(topUp('pending'));
      async.elapse(const Duration(seconds: 3));
      expect(f.state.value.stage, SettlementStage.settled);
      expect(sendKeys, isEmpty);
      f.dispose();
    });
  });

  test('disposing stops everything', () {
    fakeAsync((async) {
      final f = flow();
      sendAnswers.add(topUp('pending'));
      f.submit();
      async.flushMicrotasks();
      f.dispose();
      final n = fetches;
      async.elapse(const Duration(minutes: 5));
      expect(fetches, n);
    });
  });

  test('after a settled request the flow resets for a new one, whose settlement is reported too', () {
    fakeAsync((async) {
      final settledIds = <String>[];
      final f = flow()..onSettled = (t) => settledIds.add(t.id);
      sendAnswers.add(topUp('credited', confirmed: 500));
      f.submit();
      async.flushMicrotasks();
      expect(f.state.value.stage, SettlementStage.settled);
      f.reset();
      expect(f.state.value.stage, SettlementStage.ready);
      sendAnswers.add(topUp('credited', confirmed: 200));
      f.submit();
      async.flushMicrotasks();
      expect(f.state.value.stage, SettlementStage.settled);
      expect(settledIds, hasLength(2));
      f.dispose();
    });
  });

  test('reset is refused while a request is unresolved: its key must outlive the screen', () {
    fakeAsync((async) {
      final f = flow();
      sendAnswers.addAll(List.filled(4, const NetworkFailure(timedOut: true)));
      f.submit();
      async.flushMicrotasks();
      async.elapse(const Duration(seconds: 15));
      expect(f.state.value.stage, SettlementStage.sendUncertain);
      f.reset();
      expect(f.state.value.stage, SettlementStage.sendUncertain);
      expect(sendKeys.toSet(), hasLength(1));
      f.dispose();
    });
  });

  test('a refusal that answers a replay does not claim nothing was started', () {
    fakeAsync((async) {
      final f = flow();
      sendAnswers.addAll([
        const NetworkFailure(timedOut: true),
        const ProblemFailure(status: 409, slug: 'pending-top-up', title: 'A top-up is pending'),
      ]);
      f.submit();
      async.flushMicrotasks();
      async.elapse(const Duration(seconds: 2));
      expect(f.state.value.stage, SettlementStage.refused);
      expect(f.state.value.retried, isTrue);
      sendAnswers.add(const ProblemFailure(status: 400, slug: 'invalid-amount', title: 'Invalid amount'));
      f.submit();
      async.flushMicrotasks();
      expect(f.state.value.retried, isFalse);
      f.dispose();
    });
  });

  group('pacing (ADR 0054)', () {
    TopUp paced(int seconds, {String status = 'pending'}) =>
        TopUp.fromJson(JsonObject(topUpJson(status: status, nextCheckInS: seconds, stage: 'prompt_sent')));

    SettlementFlow<TopUp> pacedFlow({double jitter = 0, Future<TopUp> Function()? fetchWith}) => SettlementFlow<TopUp>(
      send: (key) async {
        sendKeys.add(key);
        return sendAnswers.removeAt(0) as TopUp;
      },
      fetch: (id) async {
        fetches++;
        if (fetchWith != null) return fetchWith();
        return statusAnswers.isEmpty ? paced(10) : statusAnswers.removeAt(0) as TopUp;
      },
      idOf: (t) => t.id,
      settled: (t) => t.status.settled,
      nextPoll: (t) => t.nextCheckIn,
      random: () => jitter,
    );

    test('the app asks again when the server says, not sooner', () {
      fakeAsync((async) {
        final f = pacedFlow();
        sendAnswers.add(paced(10));
        f.submit();
        async.flushMicrotasks();
        async.elapse(const Duration(milliseconds: 9900));
        expect(fetches, 0);
        async.elapse(const Duration(milliseconds: 200));
        expect(fetches, 1);
        f.dispose();
      });
    });

    test('a server pace is held between 2 and 30 seconds', () {
      fakeAsync((async) {
        final f = pacedFlow();
        sendAnswers.add(paced(1));
        statusAnswers.add(paced(600));
        f.submit();
        async.flushMicrotasks();
        async.elapse(const Duration(milliseconds: 1900));
        expect(fetches, 0, reason: 'no faster than every 2 s');
        async.elapse(const Duration(milliseconds: 200));
        expect(fetches, 1);
        async.elapse(const Duration(seconds: 29));
        expect(fetches, 1, reason: 'no slower than every 30 s');
        async.elapse(const Duration(seconds: 2));
        expect(fetches, 2);
        f.dispose();
      });
    });

    test('jitter only brings a check forward, by at most a fifth', () {
      fakeAsync((async) {
        final f = pacedFlow(jitter: 1);
        sendAnswers.add(paced(10));
        f.submit();
        async.flushMicrotasks();
        async.elapse(const Duration(milliseconds: 7900));
        expect(fetches, 0);
        async.elapse(const Duration(milliseconds: 200));
        expect(fetches, 1);
        f.dispose();
      });
    });

    test('a manual check while one is in flight does not start a second, and one timer follows', () {
      fakeAsync((async) {
        final answers = <Completer<TopUp>>[];
        var inFlight = 0;
        var most = 0;
        final f = pacedFlow(
          fetchWith: () {
            inFlight++;
            most = inFlight > most ? inFlight : most;
            final c = Completer<TopUp>();
            answers.add(c);
            return c.future.whenComplete(() => inFlight--);
          },
        );
        sendAnswers.add(paced(5));
        f.submit();
        async.flushMicrotasks();
        async.elapse(const Duration(seconds: 5)); // the scheduled check starts and hangs
        expect(fetches, 1);
        for (var i = 0; i < 5; i++) {
          f.refresh();
          f.resume();
        }
        async.flushMicrotasks();
        expect(fetches, 1, reason: 'no request while one is in flight');
        answers.single.complete(paced(5));
        async.flushMicrotasks();
        f.refresh(); // now a manual check is allowed: it replaces the timer
        async.flushMicrotasks();
        expect(fetches, 2);
        answers.last.complete(paced(5));
        async.flushMicrotasks();
        async.elapse(const Duration(seconds: 5));
        expect(fetches, 3, reason: 'one timer, not one per check');
        expect(most, 1);
        f.dispose();
      });
    });

    test('an unknown outcome stops polling and is flagged for attention', () {
      fakeAsync((async) {
        final f = pacedFlow();
        sendAnswers.add(paced(3));
        statusAnswers.add(TopUp.fromJson(JsonObject(topUpJson(status: 'unconfirmed', reason: 'mpesa_unavailable'))));
        f.submit();
        async.elapse(const Duration(seconds: 4));
        expect(f.state.value.stage, SettlementStage.settled);
        expect(f.state.value.item!.needsAttention, isTrue);
        expect(f.state.value.item!.nextCheckIn, isNull);
        final n = fetches;
        async.elapse(const Duration(minutes: 10));
        expect(fetches, n);
        f.dispose();
      });
    });
  });

  group('live stream', () {
    test('a change offered by the stream settles the item at once, without a poll', () {
      fakeAsync((async) {
        var live = true;
        final f = SettlementFlow<TopUp>(
          send: (key) async => topUp('pending'),
          fetch: (id) async {
            fetches++;
            return topUp('pending');
          },
          idOf: (t) => t.id,
          settled: (t) => t.status.settled,
          streaming: () => live,
          random: () => 0,
        );
        f.submit();
        async.flushMicrotasks();
        async.elapse(const Duration(seconds: 29));
        expect(fetches, 0, reason: 'with the stream live, polling waits 30 s');
        f.offer(TopUp.fromJson(JsonObject(topUpJson(id: 'other', status: 'credited', confirmed: 1))));
        expect(f.state.value.stage, SettlementStage.waiting, reason: 'another payment changes nothing here');
        f.offer(topUp('credited', confirmed: 500));
        expect(f.state.value.stage, SettlementStage.settled);
        async.elapse(const Duration(minutes: 5));
        expect(fetches, 0);
        live = false;
        f.dispose();
      });
    });

    test('when the stream drops, polling returns to its own pace', () {
      fakeAsync((async) {
        var live = true;
        final f = SettlementFlow<TopUp>(
          send: (key) async => topUp('pending'),
          fetch: (id) async {
            fetches++;
            return topUp('pending');
          },
          idOf: (t) => t.id,
          settled: (t) => t.status.settled,
          streaming: () => live,
          random: () => 0,
        );
        f.submit();
        async.flushMicrotasks();
        async.elapse(const Duration(seconds: 30));
        expect(fetches, 1);
        live = false;
        async.elapse(const Duration(seconds: 29));
        expect(fetches, 1, reason: 'the timer set while live runs out first');
        async.elapse(const Duration(seconds: 1));
        expect(fetches, 2);
        async.elapse(const Duration(seconds: 5)); // the backoff's third step
        expect(fetches, 3, reason: 'then the app polls at its own pace again');
        f.dispose();
      });
    });
  });
}
