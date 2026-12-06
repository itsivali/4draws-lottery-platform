import '../../../core/api/api_client.dart';
import '../../../core/api/parse.dart';
import '../domain/ticket_models.dart';

class TicketsRepository {
  const TicketsRepository(this._api);

  final ApiClient _api;

  Future<TicketConfig> config() async => parse(await _api.get('/v1/tickets/config'), TicketConfig.fromJson);

  /// Buys [quantity] tickets. The server charges, numbers and enters them in one transaction; replaying
  /// [idempotencyKey] returns the same tickets and charges nothing, which is how an uncertain purchase is settled.
  Future<TicketPurchase> buy({required int quantity, required String idempotencyKey}) async {
    final r = await _api.post('/v1/tickets', idempotencyKey: idempotencyKey, body: {'quantity': quantity});
    return parse(r, (j) => TicketPurchase.fromJson(j, replayed: r.status == 200 || r.replayed));
  }

  Future<TicketPage> mine({String? before, int limit = 30}) async =>
      parse(await _api.get('/v1/tickets', query: {'limit': '$limit', 'before': ?before}), TicketPage.fromJson);

  Future<Ticket> ticket(String idOrNumber) async =>
      parse(await _api.get('/v1/tickets/${Uri.encodeComponent(idOrNumber)}'), Ticket.fromJson);

  Future<List<Jackpot>> jackpots() async =>
      parse(await _api.get('/v1/jackpots', authenticated: false), (j) => j.list('jackpots', Jackpot.fromJson));
}
