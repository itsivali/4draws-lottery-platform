import '../../../core/api/api_client.dart';
import '../../../core/api/parse.dart';
import '../domain/complaint_models.dart';

class ComplaintsRepository {
  const ComplaintsRepository(this._api);

  final ApiClient _api;

  Future<List<Complaint>> mine() async =>
      parse(await _api.get('/v1/complaints'), (j) => j.list('complaints', Complaint.fromJson));

  Future<Complaint> get(String id) async => parse(await _api.get('/v1/complaints/$id'), Complaint.fromJson);

  Future<Complaint> lodge({
    required String category,
    required String subject,
    required String description,
    required String related,
    required String idempotencyKey,
  }) async => parse(
    await _api.post(
      '/v1/complaints',
      idempotencyKey: idempotencyKey,
      body: {'category': category, 'subject': subject, 'description': description, 'related': related},
    ),
    Complaint.fromJson,
  );

  Future<Complaint> message(String id, String body, {required String idempotencyKey}) async => parse(
    await _api.post('/v1/complaints/$id/messages', idempotencyKey: idempotencyKey, body: {'body': body}),
    Complaint.fromJson,
  );
}
