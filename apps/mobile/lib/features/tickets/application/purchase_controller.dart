import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/api/api_failure.dart';
import '../../../core/api/idempotency.dart';
import '../../../core/platform/haptics.dart';
import '../../../core/platform/preferences.dart';
import '../../account/application/account_providers.dart';
import '../../draws/application/draws_providers.dart';
import '../../wallet/application/wallet_providers.dart';
import '../data/tickets_repository.dart';
import '../domain/ticket_models.dart';
import 'pending_purchase_store.dart';
import 'tickets_providers.dart';

/// Where a purchase stands. Only the server decides; the client moves between these on its answers.
enum PurchaseStage {
  /// Nothing in flight.
  idle,

  /// Sent; waiting for the answer.
  submitting,

  /// The server issued the tickets: their numbers are shown.
  confirmed,

  /// The server refused the purchase (or the session ended): nothing was charged.
  refused,

  /// No clear answer arrived (timeout, lost connection, 5xx, still in progress). The purchase may or may not have
  /// happened: it is checked again with the same idempotency key, which can never buy twice.
  uncertain,
}

@immutable
class PurchaseFlow {
  const PurchaseFlow({
    this.stage = PurchaseStage.idle,
    this.key,
    this.quantity = 1,
    this.result,
    this.failure,
    this.checking = false,
    this.autoChecksExhausted = false,
    this.needsConsent = false,
    this.recovered = false,
  });

  final PurchaseStage stage;
  final String? key;
  final int quantity;
  final TicketPurchase? result;
  final ApiFailure? failure;

  /// A check with the same key is running.
  final bool checking;

  /// Automatic checks stopped; the player may check again.
  final bool autoChecksExhausted;

  /// An unfinished purchase from an earlier launch, too old to check without asking.
  final bool needsConsent;

  /// The purchase was found after an interruption (a lost answer or a restart), not answered first time.
  final bool recovered;

  bool get busy => stage == PurchaseStage.submitting || stage == PurchaseStage.uncertain;
}

/// The signed-in player's user id, from the server.
final currentUserIdProvider = FutureProvider<String>((ref) async => (await ref.watch(accountProvider.future)).userId);

/// The clock purchases are timed with (overridden in tests).
final purchaseClockProvider = Provider<DateTime Function()>((ref) => DateTime.now);

/// What to refresh once tickets are issued: the wallet, the limits left today, the tickets, the jackpots and draws.
final purchaseConfirmedProvider = Provider<void Function()>(
  (ref) => () {
    ref
      ..invalidate(walletStatementProvider)
      ..invalidate(ticketConfigProvider)
      ..invalidate(myTicketsProvider)
      ..invalidate(jackpotsProvider)
      ..invalidate(drawsProvider)
      ..invalidate(accountProvider);
  },
);

/// Rebuilt on every session change (app.dart), so one player's unfinished purchase never meets another's token.
final purchaseControllerProvider = NotifierProvider<PurchaseController, PurchaseFlow>(PurchaseController.new);

class PurchaseController extends Notifier<PurchaseFlow> {
  /// Waits between automatic checks of an uncertain purchase: about half a minute in all, then the player decides.
  static const reconcileDelays = [
    Duration(seconds: 1),
    Duration(seconds: 2),
    Duration(seconds: 4),
    Duration(seconds: 8),
    Duration(seconds: 15),
  ];

  /// An unfinished purchase found at launch is checked by itself only if it is this recent.
  static const autoRecoverWindow = Duration(minutes: 15);

  Timer? _timer;
  int _checks = 0;
  bool _recovering = false;

  TicketsRepository get _repo => ref.read(ticketsRepositoryProvider);
  PendingPurchaseStore get _store => ref.read(pendingPurchaseStoreProvider);
  DateTime _now() => ref.read(purchaseClockProvider)();

  @override
  PurchaseFlow build() {
    ref.onDispose(() => _timer?.cancel());
    ref.listen(currentUserIdProvider, (prev, next) {
      if (next.hasValue && prev?.value != next.value) scheduleMicrotask(_recover);
    });
    scheduleMicrotask(_recover);
    return const PurchaseFlow();
  }

  Future<void> _recover() async {
    if (_recovering || state.stage != PurchaseStage.idle) return;
    _recovering = true;
    try {
      final p = await _store.read();
      if (!ref.mounted || p == null || state.stage != PurchaseStage.idle) return;
      final String me;
      try {
        me = await ref.read(currentUserIdProvider.future);
      } on Object {
        return; // not known yet (offline, signed out): the listener above tries again when it is
      }
      if (!ref.mounted || state.stage != PurchaseStage.idle) return;
      if (p.owner != me) {
        await _clearStore(); // someone else's: they will see it in their own tickets when they sign in
        return;
      }
      final age = _now().difference(p.startedAt);
      final flow = PurchaseFlow(stage: PurchaseStage.uncertain, key: p.key, quantity: p.quantity, recovered: true);
      if (!age.isNegative && age <= autoRecoverWindow) {
        state = PurchaseFlow(
          stage: flow.stage,
          key: flow.key,
          quantity: flow.quantity,
          recovered: true,
          checking: true,
        );
        await _send(p.key, p.quantity);
      } else {
        state = PurchaseFlow(
          stage: flow.stage,
          key: flow.key,
          quantity: flow.quantity,
          recovered: true,
          needsConsent: true,
        );
      }
    } on Object {
      // the store could not be read: nothing to recover from here; the next launch asks again
    } finally {
      _recovering = false;
    }
  }

  /// Buys [quantity] tickets. Ignored while another purchase is in flight or unresolved.
  Future<void> buy(int quantity) async {
    if (state.busy || quantity < 1) return;
    final key = newIdempotencyKey();
    _checks = 0;
    state = PurchaseFlow(stage: PurchaseStage.submitting, key: key, quantity: quantity);
    final String owner;
    try {
      owner = await ref.read(currentUserIdProvider.future);
    } on ApiFailure catch (f) {
      if (ref.mounted && state.key == key) state = PurchaseFlow(stage: PurchaseStage.refused, key: key, failure: f);
      return;
    } on Object catch (e) {
      if (ref.mounted && state.key == key) {
        state = PurchaseFlow(
          stage: PurchaseStage.refused,
          key: key,
          failure: NetworkFailure(cause: e),
        );
      }
      return;
    }
    if (!ref.mounted || state.key != key) return;
    // kept before sending, so a crash between the two can never lose track of a purchase that may have been made.
    // If it cannot be kept, nothing is sent: an untracked purchase is worse than none.
    try {
      await _store.write(PendingPurchase(key: key, owner: owner, quantity: quantity, startedAt: _now()));
    } on Object catch (e) {
      if (ref.mounted && state.key == key) {
        state = PurchaseFlow(
          stage: PurchaseStage.refused,
          key: key,
          failure: NetworkFailure(cause: e),
        );
      }
      return;
    }
    await _send(key, quantity);
  }

  /// Checks an uncertain purchase again, with its original key and quantity.
  Future<void> checkAgain() async {
    final key = state.key;
    if (state.stage != PurchaseStage.uncertain || key == null || state.checking) return;
    _timer?.cancel();
    _checks = state.needsConsent ? 0 : reconcileDelays.length;
    state = PurchaseFlow(
      stage: PurchaseStage.uncertain,
      key: key,
      quantity: state.quantity,
      checking: true,
      recovered: state.recovered,
    );
    await _send(key, state.quantity);
  }

  /// Sets an unresolved purchase aside once automatic checks are exhausted: it stays tracked and is asked about.
  void setAside() {
    if (state.stage != PurchaseStage.uncertain || state.checking || !state.autoChecksExhausted) return;
    _timer?.cancel();
    state = PurchaseFlow(
      stage: PurchaseStage.uncertain,
      key: state.key,
      quantity: state.quantity,
      needsConsent: true,
      recovered: true,
    );
  }

  /// Stops tracking an old unfinished purchase without sending it. If it did happen it shows in My tickets.
  Future<void> forget() async {
    if (state.stage != PurchaseStage.uncertain || !state.needsConsent) return;
    state = const PurchaseFlow();
    ref.read(purchaseConfirmedProvider)();
    await _clearStore();
  }

  void dismiss() {
    if (state.stage == PurchaseStage.confirmed || state.stage == PurchaseStage.refused) state = const PurchaseFlow();
  }

  Future<void> _send(String key, int quantity) async {
    final reconciling = state.stage == PurchaseStage.uncertain;
    try {
      final r = await _repo.buy(quantity: quantity, idempotencyKey: key);
      if (!ref.mounted || state.key != key) return;
      state = PurchaseFlow(
        stage: PurchaseStage.confirmed,
        key: key,
        quantity: quantity,
        result: r,
        recovered: state.recovered || reconciling,
      );
      await _clearStore();
      ref.read(hapticsProvider).play(HapticEvent.confirmed);
      ref.read(purchaseConfirmedProvider)();
    } on ApiFailure catch (f) {
      if (!ref.mounted || state.key != key) return;
      if (f.outcomeUncertain) {
        _uncertain(key, quantity, f);
      } else if (f is SessionEndedFailure) {
        // the purchase stays tracked: its owner can still check it after signing in again
        state = PurchaseFlow(
          stage: PurchaseStage.refused,
          key: key,
          quantity: quantity,
          failure: f,
          recovered: reconciling,
        );
      } else {
        await _clearStore();
        state = PurchaseFlow(
          stage: PurchaseStage.refused,
          key: key,
          quantity: quantity,
          failure: f,
          recovered: reconciling,
        );
      }
    } on Object catch (e) {
      // anything the client did not expect (a parser, a platform channel): never a stuck spinner
      if (!ref.mounted || state.key != key) return;
      _uncertain(key, quantity, NetworkFailure(cause: e));
    }
  }

  Future<void> _clearStore() async {
    try {
      await _store.clear();
    } on Object {
      // a stale record is harmless: recovery finds the purchase already answered and shows it
    }
  }

  void _uncertain(String key, int quantity, ApiFailure f) {
    final more = _checks < reconcileDelays.length;
    state = PurchaseFlow(
      stage: PurchaseStage.uncertain,
      key: key,
      quantity: quantity,
      failure: f,
      autoChecksExhausted: !more,
      recovered: state.recovered,
    );
    if (!more) return;
    final wait = f is ProblemFailure && f.retryAfter != null && f.retryAfter! > reconcileDelays[_checks]
        ? f.retryAfter!
        : reconcileDelays[_checks];
    _checks++;
    _timer = Timer(wait, () {
      if (!ref.mounted || state.key != key || state.stage != PurchaseStage.uncertain) return;
      state = PurchaseFlow(
        stage: PurchaseStage.uncertain,
        key: key,
        quantity: quantity,
        failure: f,
        checking: true,
        recovered: state.recovered,
      );
      unawaited(_send(key, quantity));
    });
  }
}
