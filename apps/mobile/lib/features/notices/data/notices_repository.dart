import '../../../core/api/api_client.dart';
import '../../../core/api/parse.dart';
import '../domain/notice_models.dart';

class NoticesRepository {
  const NoticesRepository(this._api);

  final ApiClient _api;

  Future<NoticePage> page({int limit = 50, String? before}) async =>
      parse(await _api.get('/v1/notices', query: {'limit': '$limit', 'before': ?before}), NoticePage.fromJson);

  /// Marks every unread notice read.
  Future<void> markAllRead({required String idempotencyKey}) async {
    await _api.post('/v1/notices/read', idempotencyKey: idempotencyKey, body: const <String, Object?>{});
  }

  Future<Map<String, bool>> preferences() async =>
      parse(await _api.get('/v1/notices/preferences'), (j) => {for (final k in j.raw.keys) k: j.boolean(k)});

  Future<Map<String, bool>> setPreference(String kind, bool on, {required String idempotencyKey}) async => parse(
    await _api.put('/v1/notices/preferences', idempotencyKey: idempotencyKey, body: {kind: on}),
    (j) => {for (final k in j.raw.keys) k: j.boolean(k)},
  );
}
