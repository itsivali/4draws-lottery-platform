import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../app/providers.dart';
import '../data/tickets_repository.dart';
import '../domain/ticket_models.dart';

final ticketsRepositoryProvider = Provider<TicketsRepository>((ref) => TicketsRepository(ref.watch(apiClientProvider)));

/// The price and limits in force, and the player's tickets left today.
final ticketConfigProvider = FutureProvider<TicketConfig>((ref) => ref.watch(ticketsRepositoryProvider).config());

/// The four jackpots and their current draws (public).
final jackpotsProvider = FutureProvider<List<Jackpot>>((ref) => ref.watch(ticketsRepositoryProvider).jackpots());

/// The player's latest tickets (the first page).
final myTicketsProvider = FutureProvider<TicketPage>((ref) => ref.watch(ticketsRepositoryProvider).mine());

/// One ticket, by id or number.
final ticketProvider = FutureProvider.family<Ticket, String>(
  (ref, id) => ref.watch(ticketsRepositoryProvider).ticket(id),
);
