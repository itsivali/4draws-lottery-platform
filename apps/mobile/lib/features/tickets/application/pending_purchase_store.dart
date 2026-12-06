import 'dart:convert';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';

/// A purchase whose outcome the app has not learned yet: its idempotency key (not a secret: it only works with the
/// player's own token), whose purchase it is, how many tickets, and when it was sent.
class PendingPurchase {
  const PendingPurchase({required this.key, required this.owner, required this.quantity, required this.startedAt});

  final String key;

  /// The player's user id. Keys are scoped per player, so a key replayed under someone else's session would buy them
  /// new tickets: it is only ever checked for its owner.
  final String owner;

  /// Replayed with the same quantity: the server refuses a key reused for another quantity.
  final int quantity;
  final DateTime startedAt;
}

abstract interface class PendingPurchaseStore {
  Future<PendingPurchase?> read();
  Future<void> write(PendingPurchase p);
  Future<void> clear();
}

/// One JSON value, written in one call: a crash mid-write leaves the old record or the new one, never half of one.
class PrefsPendingPurchaseStore implements PendingPurchaseStore {
  const PrefsPendingPurchaseStore(this._prefs);

  static const _record = 'pending_ticket_purchase';
  static const _wheelRecord = 'pending_play'; // left by app builds from before tickets: dropped
  final SharedPreferencesAsync _prefs;

  @override
  Future<PendingPurchase?> read() async {
    await _prefs.remove(_wheelRecord);
    final raw = await _prefs.getString(_record);
    if (raw == null) return null;
    try {
      final j = jsonDecode(raw) as Map<String, Object?>;
      final key = j['key'], owner = j['owner'], quantity = j['quantity'];
      final at = DateTime.tryParse(j['started_at'] as String? ?? '');
      if (key is String && owner is String && quantity is int && at != null) {
        return PendingPurchase(key: key, owner: owner, quantity: quantity, startedAt: at);
      }
    } on FormatException {
      // unreadable: treated as absent
    }
    return null;
  }

  @override
  Future<void> write(PendingPurchase p) => _prefs.setString(
    _record,
    jsonEncode({
      'key': p.key,
      'owner': p.owner,
      'quantity': p.quantity,
      'started_at': p.startedAt.toUtc().toIso8601String(),
    }),
  );

  @override
  Future<void> clear() => _prefs.remove(_record);
}

class MemoryPendingPurchaseStore implements PendingPurchaseStore {
  PendingPurchase? value;

  @override
  Future<PendingPurchase?> read() async => value;

  @override
  Future<void> write(PendingPurchase p) async => value = p;

  @override
  Future<void> clear() async => value = null;
}

final pendingPurchaseStoreProvider = Provider<PendingPurchaseStore>(
  (ref) => PrefsPendingPurchaseStore(SharedPreferencesAsync()),
);
