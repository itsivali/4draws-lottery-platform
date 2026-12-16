import 'package:flutter/material.dart';

import '../../../app/theme/tokens.dart';
import '../../../core/formatting/dates.dart';
import '../../../core/formatting/money.dart';
import '../../../core/widgets/hero_card.dart';
import '../../tickets/domain/ticket_models.dart';
import '../../tickets/presentation/jackpot_growth.dart';
import 'draw_copy.dart';

/// The four jackpots as they stand now, each with what a ticket adds and when its draw closes. They live on the Draws
/// page; the Tickets page shows the player's tickets and their raffle numbers, never these balances.
class JackpotsPanel extends StatelessWidget {
  const JackpotsPanel({super.key, required this.jackpots});

  final List<Jackpot> jackpots;

  @override
  Widget build(BuildContext context) {
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    return HeroCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Semantics(
            header: true,
            child: Text('The jackpots now', style: t.titleMedium?.copyWith(color: c.onHero)),
          ),
          const SizedBox(height: Space.md),
          Wrap(
            spacing: Space.lg,
            runSpacing: Space.md,
            children: [
              for (final j in jackpots)
                SizedBox(
                  width: 140,
                  child: MergeSemantics(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(drawTypeLabel(j.type), style: t.labelMedium?.copyWith(color: c.onHeroMuted)),
                        Text(
                          formatKes(j.jackpotKes),
                          style: t.titleLarge?.copyWith(color: c.onHero, fontWeight: FontWeight.w700),
                        ),
                        Text(
                          jackpotSubline(j, formatEat(j.closesAt)),
                          style: t.bodySmall?.copyWith(color: c.onHeroMuted),
                        ),
                      ],
                    ),
                  ),
                ),
            ],
          ),
          if (addsToAll(jackpots)) ...[
            const SizedBox(height: Space.md),
            Text(everyTicketAdds, style: t.bodySmall?.copyWith(color: c.onHeroMuted)),
          ],
        ],
      ),
    );
  }
}
