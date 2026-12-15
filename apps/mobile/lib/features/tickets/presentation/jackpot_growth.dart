import '../../../core/formatting/money.dart';
import '../domain/ticket_models.dart';

/// The line under a jackpot's amount: how much each ticket adds and when entries close.
String jackpotSubline(Jackpot j, String closes) =>
    j.perTicketKes == null ? 'closes $closes' : '+${formatKes(j.perTicketKes!)} a ticket · closes $closes';

/// Whether the server said what a ticket adds to every jackpot (an older server does not).
bool addsToAll(List<Jackpot> jackpots) => jackpots.isNotEmpty && jackpots.every((j) => j.perTicketKes != null);

/// Under the jackpots: one ticket feeds all four.
const everyTicketAdds = 'Every ticket you buy adds to all four jackpots, so they grow until each draw.';
