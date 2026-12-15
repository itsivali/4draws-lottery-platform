import '../../../core/api/json.dart';
import '../../draws/domain/draw_models.dart';

/// A ticket's place in one of its four draws (ADR 0043). The server decides everything here.
class Participation {
  const Participation({
    required this.type,
    required this.periodStart,
    required this.periodEnd,
    required this.drawStatus,
    required this.won,
    this.drawId,
    this.entryNo,
    this.entryRef,
    this.selectionMethod = 'drand',
    this.prizeRank,
    this.prizeKes,
  });

  factory Participation.fromJson(JsonObject j) => Participation(
    type: DrawType.values.byName(j.str('draw_type')),
    periodStart: j.date('period_start'),
    periodEnd: j.date('period_end'),
    drawStatus: j.str('draw_status'),
    won: j.boolean('won'),
    drawId: j.strOrNull('draw_id'),
    entryNo: j.intOrNull('entry_no'),
    entryRef: j.strOrNull('entry_ref'),
    selectionMethod: j.strOrNull('selection_method') ?? 'drand',
    prizeRank: j.intOrNull('prize_rank'),
    prizeKes: j.intOrNull('prize_kes'),
  );

  final DrawType type;
  final DateTime periodStart;
  final DateTime periodEnd;

  /// scheduled, open, frozen, signed, conducted, approved, paid or voided.
  final String drawStatus;
  final bool won;
  final String? drawId;
  final int? entryNo;

  /// The draw-entry number as printed on the slip ("001247"): this ticket's number in this one draw, not the ticket
  /// number. A physical draw gives it at payment; a digital draw when its entries close (ADR 0060).
  final String? entryRef;

  /// drand (winners picked by the server from public randomness) or physical (a presenter draws printed slips).
  final String selectionMethod;
  final int? prizeRank;
  final int? prizeKes;

  bool get physical => selectionMethod == 'physical';

  /// Winners are drawn for this period. A physical draw's results are public only once two officials approve them.
  bool get drawn => physical
      ? drawStatus == 'approved' || drawStatus == 'paid'
      : drawStatus == 'conducted' || drawStatus == 'approved' || drawStatus == 'paid';
}

/// A numbered ticket: its number was drawn at random by the server and never changes.
class Ticket {
  const Ticket({
    required this.id,
    required this.number,
    required this.purchaseId,
    required this.priceKes,
    required this.status,
    required this.purchasedAt,
    required this.purchaseDate,
    required this.draws,
    this.refundedAt,
  });

  factory Ticket.fromJson(JsonObject j) => Ticket(
    id: j.str('id'),
    number: j.str('ticket_number'),
    purchaseId: j.str('purchase_id'),
    priceKes: j.integer('price_kes'),
    status: j.str('status'),
    purchasedAt: j.instant('purchased_at'),
    purchaseDate: j.date('purchase_date'),
    draws: j.list('draws', Participation.fromJson),
    refundedAt: j.instantOrNull('refunded_at'),
  );

  final String id;
  final String number;
  final String purchaseId;
  final int priceKes;

  /// paid or refunded.
  final String status;
  final DateTime purchasedAt;
  final DateTime purchaseDate;
  final List<Participation> draws;
  final DateTime? refundedAt;

  bool get refunded => status == 'refunded';

  /// What the ticket has won in all its draws so far.
  int get wonKes => draws.fold(0, (a, d) => a + (d.won ? d.prizeKes ?? 0 : 0));
}

/// What became of the tickets an M-Pesa top-up pays for (ADR 0057).
enum TicketOrderStatus {
  /// The payment is not confirmed yet.
  waiting,

  /// Confirmed, and the tickets were bought in the same step.
  bought,

  /// Confirmed or not, the tickets were not bought: any money paid stayed in the wallet.
  notBought,
}

/// The tickets a top-up was asked for ("Buy with M-Pesa"), and what became of them.
class TicketOrder {
  const TicketOrder({required this.quantity, required this.status, this.reason, this.tickets = const []});

  factory TicketOrder.fromJson(JsonObject j) => TicketOrder(
    quantity: j.integer('quantity'),
    status: switch (j.str('status')) {
      'bought' => TicketOrderStatus.bought,
      'not_bought' => TicketOrderStatus.notBought,
      _ => TicketOrderStatus.waiting,
    },
    reason: j.strOrNull('reason'),
    tickets: j.raw['tickets'] == null ? const [] : j.list('tickets', Ticket.fromJson),
  );

  final int quantity;
  final TicketOrderStatus status;

  /// Why the tickets were not bought: daily_limit, spend_limit, loss_limit, restricted, in_debt, low_balance,
  /// draw_closing, not_on_sale, account, too_late, not_paid or error.
  final String? reason;
  final List<Ticket> tickets;
}

/// One purchase of one or more tickets, as the server answered it.
class TicketPurchase {
  const TicketPurchase({
    required this.id,
    required this.quantity,
    required this.unitPriceKes,
    required this.totalKes,
    required this.purchasedAt,
    required this.tickets,
    required this.balanceKes,
    this.replayed = false,
  });

  factory TicketPurchase.fromJson(JsonObject j, {bool replayed = false}) => TicketPurchase(
    id: j.str('id'),
    quantity: j.integer('quantity'),
    unitPriceKes: j.integer('unit_price_kes'),
    totalKes: j.integer('total_kes'),
    purchasedAt: j.instant('purchased_at'),
    tickets: j.list('tickets', Ticket.fromJson),
    balanceKes: j.integer('balance_kes'),
    replayed: replayed,
  );

  final String id;
  final int quantity;
  final int unitPriceKes;
  final int totalKes;
  final DateTime purchasedAt;
  final List<Ticket> tickets;
  final int balanceKes;

  /// The same purchase answered again (a retry with its key): nothing new was charged.
  final bool replayed;
}

/// The price and limits in force, and how many tickets the player may still buy today.
class TicketConfig {
  const TicketConfig({
    required this.priceKes,
    required this.maxPerPurchase,
    required this.maxPerDay,
    required this.remainingToday,
  });

  factory TicketConfig.fromJson(JsonObject j) => TicketConfig(
    priceKes: j.integer('price_kes'),
    maxPerPurchase: j.integer('max_per_purchase'),
    maxPerDay: j.integer('max_per_day'),
    remainingToday: j.integer('remaining_today'),
  );

  final int priceKes;
  final int maxPerPurchase;
  final int maxPerDay;
  final int remainingToday;
}

/// One of the four jackpots as it stands, with its current draw.
class Jackpot {
  const Jackpot({
    required this.type,
    required this.jackpotKes,
    required this.periodStart,
    required this.periodEnd,
    required this.closesAt,
    required this.drawnAt,
    required this.entries,
    this.drawId,
    this.perTicketKes,
    this.payoutBps,
    this.companyBps,
  });

  factory Jackpot.fromJson(JsonObject j) => Jackpot(
    type: DrawType.values.byName(j.str('draw_type')),
    jackpotKes: j.integer('jackpot_kes'),
    periodStart: j.date('period_start'),
    periodEnd: j.date('period_end'),
    closesAt: j.instant('closes_at'),
    drawnAt: j.instant('drawn_at'),
    entries: j.integer('entries'),
    drawId: j.strOrNull('draw_id'),
    perTicketKes: j.intOrNull('per_ticket_kes'),
    payoutBps: j.intOrNull('payout_bps'),
    companyBps: j.intOrNull('company_bps'),
  );

  final DrawType type;
  final int jackpotKes;
  final DateTime periodStart;
  final DateTime periodEnd;
  final DateTime closesAt;
  final DateTime drawnAt;
  final int entries;
  final String? drawId;

  /// What one ticket sold now adds to this jackpot; null from a server that does not say.
  final int? perTicketKes;

  /// The shares of the jackpot a draw pays to its winners and gives the company, in basis points; what neither takes
  /// stays in the jackpot for the next draw.
  final int? payoutBps;
  final int? companyBps;
}

/// How the price of a ticket sold now is shared out.
class TicketSplit {
  const TicketSplit({required this.priceKes, required this.charityKes, required this.companyKes});

  factory TicketSplit.fromJson(JsonObject j) => TicketSplit(
    priceKes: j.integer('price_kes'),
    charityKes: j.integer('charity_kes'),
    companyKes: j.integer('company_kes'),
  );

  final int priceKes;
  final int charityKes;
  final int companyKes;
}

/// The four jackpots and how a ticket feeds them.
class JackpotBoard {
  const JackpotBoard({required this.jackpots, this.ticket});

  factory JackpotBoard.fromJson(JsonObject j) => JackpotBoard(
    jackpots: j.list('jackpots', Jackpot.fromJson),
    ticket: j.objectOrNull('ticket') == null ? null : TicketSplit.fromJson(j.object('ticket')),
  );

  final List<Jackpot> jackpots;

  /// Null from a server that does not say, or before any ticket configuration exists.
  final TicketSplit? ticket;

  /// Whether there is enough to explain the split: the ticket's parts and each jackpot's part.
  bool get explainsSplit => ticket != null && jackpots.isNotEmpty && jackpots.every((j) => j.perTicketKes != null);
}

/// A page of the player's tickets, newest first.
class TicketPage {
  const TicketPage({required this.tickets, this.nextBefore});

  factory TicketPage.fromJson(JsonObject j) =>
      TicketPage(tickets: j.list('tickets', Ticket.fromJson), nextBefore: j.strOrNull('next_before'));

  final List<Ticket> tickets;
  final String? nextBefore;
}
