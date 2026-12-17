import 'package:flutter/material.dart';

import '../../../app/theme/tokens.dart';
import '../../../core/formatting/money.dart';
import '../../tickets/domain/ticket_models.dart';
import '../../tickets/presentation/ticket_copy.dart';
import '../domain/draw_models.dart';

/// What a player sees of the jackpots: the four draws in their fixed order, each with its amount as the server reports
/// it, and nothing else. What a ticket costs is shown where tickets are bought, and how the jackpots are funded is on
/// How it works; neither belongs here (owner, 2026-12-17).
///
/// A draw the server did not report says so rather than showing an amount, so a missing value never reads as KES 0 and
/// never takes another draw's place. Two tiles a row on a phone, four on a wide screen, one at large text sizes.
class JackpotAmounts extends StatelessWidget {
  const JackpotAmounts({super.key, required this.jackpots, this.onHero = false});

  final List<Jackpot> jackpots;

  /// Painted on the indigo hero card (the Draws page) rather than on a white card (Home).
  final bool onHero;

  static const unavailable = 'Not available';

  @override
  Widget build(BuildContext context) {
    final scaler = MediaQuery.textScalerOf(context);
    return LayoutBuilder(
      builder: (context, box) {
        // two share a row while each has room for "KES 420,000" at the player's text size (one column at large sizes);
        // an amount too long for its tile is scaled down to fit on one line rather than broken or cut off
        final minTile = scaler.scale(130);
        final columns = box.maxWidth >= 4 * minTile + 3 * Space.md
            ? 4
            : box.maxWidth >= 2 * minTile + Space.md
            ? 2
            : 1;
        final tiles = [
          for (final type in DrawType.values)
            _JackpotTile(type: type, jackpot: jackpots.where((j) => j.type == type).firstOrNull, onHero: onHero),
        ];
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (var r = 0; r < tiles.length; r += columns) ...[
              if (r > 0) const SizedBox(height: Space.md),
              IntrinsicHeight(
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    for (var i = r; i < r + columns; i++) ...[
                      if (i > r) const SizedBox(width: Space.md),
                      Expanded(child: tiles[i]),
                    ],
                  ],
                ),
              ),
            ],
          ],
        );
      },
    );
  }
}

class _JackpotTile extends StatelessWidget {
  const _JackpotTile({required this.type, required this.jackpot, required this.onHero});

  final DrawType type;
  final Jackpot? jackpot;
  final bool onHero;

  @override
  Widget build(BuildContext context) {
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    final name = drawTypeShort(type);
    final j = jackpot;
    final amount = j == null ? JackpotAmounts.unavailable : formatKes(j.jackpotKes);
    return Semantics(
      container: true,
      label: '$name jackpot, $amount',
      excludeSemantics: true,
      child: Container(
        padding: const EdgeInsets.all(Space.md),
        decoration: BoxDecoration(
          color: onHero ? c.glass : c.surfaceMuted,
          borderRadius: BorderRadius.circular(Radii.md),
          border: Border.all(color: onHero ? c.glassBorder : c.border),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            Text(
              name.toUpperCase(),
              style: t.labelMedium?.copyWith(color: onHero ? c.onHeroMuted : c.inkMuted, letterSpacing: 0.8),
            ),
            const SizedBox(height: Space.xs),
            if (j == null)
              Text(amount, style: t.bodyMedium?.copyWith(color: onHero ? c.onHeroMuted : c.inkMuted))
            else if (!amount.startsWith('KES '))
              // never for a jackpot (they are not negative), but a "−KES" amount is shown whole rather than cut
              Text(
                amount,
                style: t.titleLarge?.copyWith(color: onHero ? c.onHero : c.ink, fontWeight: FontWeight.w700),
              )
            else
              FittedBox(
                fit: BoxFit.scaleDown,
                alignment: AlignmentDirectional.centerStart,
                child: Text.rich(
                  TextSpan(
                    children: [
                      // the currency smaller than the figure, beside it, as on the balance
                      TextSpan(
                        text: 'KES ',
                        style: t.titleSmall?.copyWith(color: onHero ? c.onHeroMuted : c.inkMuted),
                      ),
                      TextSpan(
                        text: amount.substring('KES '.length),
                        style: t.titleLarge?.copyWith(color: onHero ? c.onHero : c.ink, fontWeight: FontWeight.w700),
                      ),
                    ],
                  ),
                  maxLines: 1,
                  softWrap: false,
                ),
              ),
          ],
        ),
      ),
    );
  }
}
