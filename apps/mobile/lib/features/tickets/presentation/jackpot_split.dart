import 'package:flutter/material.dart';

import '../../../app/theme/tokens.dart';
import '../../../core/formatting/money.dart';
import '../domain/ticket_models.dart';
import 'ticket_copy.dart';

/// A share in basis points as a percentage: 7500 → "75%", 7550 → "75.5%".
String percentOf(int bps) {
  final whole = bps ~/ 100, rest = bps % 100;
  if (rest == 0) return '$whole%';
  final frac = (rest % 10 == 0 ? rest ~/ 10 : rest).toString();
  return '$whole.${rest < 10 ? '0' : ''}$frac%';
}

/// The line under a jackpot's amount: how much each ticket adds and when entries close.
String jackpotSubline(Jackpot j, String closes) =>
    j.perTicketKes == null ? 'closes $closes' : '+${formatKes(j.perTicketKes!)} a ticket · closes $closes';

/// "Where the money comes from": opens the explanation of how a ticket is shared out.
class JackpotSplitLink extends StatelessWidget {
  const JackpotSplitLink({super.key, required this.board, this.onHero = false});

  final JackpotBoard board;

  /// On the indigo hero card, the link takes the hero's text colour.
  final bool onHero;

  @override
  Widget build(BuildContext context) {
    if (!board.explainsSplit) return const SizedBox.shrink();
    final c = context.colors;
    return Align(
      alignment: AlignmentDirectional.centerStart,
      child: TextButton.icon(
        style: onHero ? TextButton.styleFrom(foregroundColor: c.onHero) : null,
        onPressed: () => showJackpotSplit(context, board),
        icon: const Icon(Icons.info_outline_rounded, size: 18),
        label: const Text('Where the money comes from'),
      ),
    );
  }
}

/// How the price of a ticket is shared between the four jackpots, charity and the company, and what a draw pays out.
Future<void> showJackpotSplit(BuildContext context, JackpotBoard board) => showModalBottomSheet<void>(
  context: context,
  isScrollControlled: true,
  useSafeArea: true,
  showDragHandle: true,
  builder: (_) => JackpotSplitView(board: board),
);

class JackpotSplitView extends StatelessWidget {
  const JackpotSplitView({super.key, required this.board});

  final JackpotBoard board;

  @override
  Widget build(BuildContext context) {
    final t = Theme.of(context).textTheme;
    final c = context.colors;
    final ticket = board.ticket!;
    Widget row(String label, int kes, {bool strong = false}) => MergeSemantics(
      child: Padding(
        padding: const EdgeInsets.symmetric(vertical: Space.xs),
        child: Row(
          children: [
            Expanded(child: Text(label, style: strong ? t.titleSmall : t.bodyMedium)),
            const SizedBox(width: Space.md),
            Text(formatKes(kes), style: strong ? t.titleSmall : t.bodyLarge),
          ],
        ),
      ),
    );
    final payouts = {for (final j in board.jackpots) (j.payoutBps, j.companyBps)};
    final String atEachDraw;
    if (payouts.length == 1 && payouts.first.$1 != null && payouts.first.$2 != null) {
      final (payout, company) = payouts.first;
      atEachDraw =
          'At each draw, ${percentOf(payout!)} of that jackpot is shared by its winners, the first prize the largest, '
          'and ${percentOf(company!)} goes to the company.';
    } else {
      atEachDraw = 'At each draw, most of that jackpot is shared by its winners, the first prize the largest.';
    }
    return SingleChildScrollView(
      padding: const EdgeInsets.fromLTRB(Space.xl, 0, Space.xl, Space.xl),
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 560),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Semantics(header: true, focused: true, child: Text('Where the money comes from', style: t.titleLarge)),
            const SizedBox(height: Space.sm),
            Text(
              'Every ticket costs ${formatKes(ticket.priceKes)} and is in all four draws. This is how its price is shared out:',
              style: t.bodyMedium,
            ),
            const SizedBox(height: Space.md),
            for (final j in board.jackpots) row('${drawTypeShort(j.type)} jackpot', j.perTicketKes!),
            row('Charity', ticket.charityKes),
            row('The company, to run the game', ticket.companyKes),
            Divider(color: c.outline, height: Space.lg),
            row('A ticket', ticket.priceKes, strong: true),
            const SizedBox(height: Space.lg),
            Text(
              'So each jackpot grows with every ticket sold until its draw. The company may also add money of its own.',
              style: t.bodyMedium,
            ),
            const SizedBox(height: Space.sm),
            Text(atEachDraw, style: t.bodyMedium),
            const SizedBox(height: Space.sm),
            Text(
              'Whatever is not paid out, such as a prize when fewer players are in a draw, stays in the jackpot for the '
              'next one.',
              style: t.bodyMedium,
            ),
            const SizedBox(height: Space.sm),
            Text(
              'The split can change for tickets sold later; a ticket always keeps the split it was sold under.',
              style: t.bodySmall?.copyWith(color: c.inkMuted),
            ),
          ],
        ),
      ),
    );
  }
}
