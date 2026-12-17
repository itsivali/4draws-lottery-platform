import 'package:flutter/material.dart';

import '../../../app/theme/tokens.dart';
import '../../../core/widgets/hero_card.dart';
import '../../tickets/domain/ticket_models.dart';
import 'jackpot_amounts.dart';

/// The four jackpots as they stand now, on the Draws page: the amounts only. When each draw closes is in the list of
/// draws below it; how the jackpots are funded is on How it works.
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
            child: Text('Jackpots', style: t.titleMedium?.copyWith(color: c.onHero)),
          ),
          const SizedBox(height: Space.md),
          JackpotAmounts(jackpots: jackpots, onHero: true),
        ],
      ),
    );
  }
}
