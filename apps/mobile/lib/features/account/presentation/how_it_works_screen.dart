import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../app/theme/tokens.dart';
import '../../../core/formatting/money.dart';
import '../../../core/widgets/app_card.dart';
import '../../../core/widgets/content_frame.dart';
import '../../tickets/application/tickets_providers.dart';

/// The rules as the server applies them (ADR 0043). Numbers the server publishes (the price, the daily limit) are read
/// from it; nothing here is estimated.
class HowItWorksScreen extends ConsumerWidget {
  const HowItWorksScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final config = ref.watch(ticketConfigProvider).value;
    final price = config?.priceKes;
    final cap = config?.maxPerDay;
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    Widget section(IconData icon, String title, List<String> lines) => AppCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Container(
                width: 36,
                height: 36,
                decoration: BoxDecoration(color: c.primaryContainer, borderRadius: BorderRadius.circular(Radii.sm)),
                child: ExcludeSemantics(child: Icon(icon, size: 20, color: c.onPrimaryContainer)),
              ),
              const SizedBox(width: Space.md),
              Expanded(
                child: Semantics(header: true, child: Text(title, style: t.titleMedium)),
              ),
            ],
          ),
          const SizedBox(height: Space.md),
          for (final (i, l) in lines.indexed)
            Padding(
              padding: EdgeInsets.only(bottom: i == lines.length - 1 ? 0 : Space.sm),
              child: Text(l, style: t.bodyMedium),
            ),
        ],
      ),
    );
    return PageScaffold(
      title: 'How it works',
      children: [
        section(Icons.confirmation_number_outlined, 'Tickets', [
          'A ticket costs ${price == null ? 'the price shown on Tickets' : formatKes(price)}, paid from your wallet.',
          'You can buy up to ${cap ?? 'a set number of'} tickets a day. The day runs from midnight to midnight Nairobi time.',
          'Each ticket gets its own number, drawn at random by our server the moment you buy it. It never changes.',
        ]),
        section(Icons.event_rounded, 'Four draws for every ticket', [
          'A ticket is one entry in the draw of the day, the week (Monday to Sunday), the month and the quarter it was bought in.',
          'Winning one draw does not take a ticket out of the others.',
          'A period closes at midnight Nairobi time after its last day; its entries are sealed a few minutes later.',
        ]),
        section(Icons.savings_outlined, 'The jackpots', [
          'Part of every ticket goes to each of the four jackpots, and the company may add money of its own. Part of '
              'every ticket also goes to charity, as the law requires of a public lottery.',
          'At each draw most of its jackpot goes to three winners, the first prize the largest. If fewer than three '
              'players are in a draw, what could not be won stays in the jackpot for the next one.',
          'Prizes are paid to your M-Pesa number. Tax is withheld as the law requires.',
        ]),
        section(Icons.verified_rounded, 'Fair draws', [
          'Before a draw, its list of entries is sealed with a fingerprint. Each ticket has its own raffle number in '
              'each of its four draws, shown on the ticket under the name of the draw; the presenter calls only the '
              'number of the draw being held. Your Unique Ticket Number is never called.',
          'In a physical draw, every entry is printed on its own numbered slip. The slips are counted, folded and mixed '
              'in a drum, and a presenter draws them in front of witnesses. One official records the number called out '
              'and a second checks it against the slip; the platform confirms it is an entry of that draw.',
          'In a digital draw, the winners come from a secret company seed and a public randomness beacon (drand) '
              'published after the entries close.',
          'Two officials approve every result before it is published, and anyone can recheck a draw from its certificate.',
        ]),
        section(Icons.badge_rounded, 'Who can buy tickets', [
          'You must be 18 or older and verify your Kenyan national ID. Your number is confirmed by your first M-Pesa top-up.',
        ]),
      ],
    );
  }
}
