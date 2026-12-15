import '../../../core/api/api_client.dart';
import '../../../core/api/parse.dart';
import '../../wallet/domain/wallet_models.dart';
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

  /// Buys [quantity] tickets in one step when the wallet is short (ADR 0057): an M-Pesa prompt asks for the
  /// difference, and the server buys the tickets when the payment is confirmed. The answer is the top-up; its
  /// ticket order says what became of the tickets. Replaying [idempotencyKey] answers with the same top-up.
  Future<TopUp> buyWithMpesa({required int quantity, required String idempotencyKey}) async => parse(
    await _api.post('/v1/tickets/mpesa', idempotencyKey: idempotencyKey, body: {'quantity': quantity}),
    TopUp.fromJson,
  );

  Future<TicketPage> mine({String? before, int limit = 30}) async =>
      parse(await _api.get('/v1/tickets', query: {'limit': '$limit', 'before': ?before}), TicketPage.fromJson);

  Future<Ticket> ticket(String idOrNumber) async =>
      parse(await _api.get('/v1/tickets/${Uri.encodeComponent(idOrNumber)}'), Ticket.fromJson);

  Future<List<Jackpot>> jackpots() async =>
      parse(await _api.get('/v1/jackpots', authenticated: false), (j) => j.list('jackpots', Jackpot.fromJson));
}
