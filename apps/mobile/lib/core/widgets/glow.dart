import 'package:flutter/material.dart';

import '../../app/theme/theme.dart';
import '../../app/theme/tokens.dart';

// Shared shapes (MASTER.md §5, §7): the big amount, the quick actions on a hero surface, a round icon button and the
// segmented toggle. Every one is drawn in code from the
// theme's colours; none of them carries meaning by colour alone.

/// A sum as a big numeral: the currency small and muted, the figure large and tightly set. It is one
/// text (so it reads, and is found, as "KES 1,250") and shrinks to fit rather than wrap.
class BigAmount extends StatelessWidget {
  const BigAmount({super.key, required this.text, this.style, this.color, this.unitColor});

  /// The formatted sum, such as "KES 1,250".
  final String text;
  final TextStyle? style;
  final Color? color;

  /// The currency's colour: muted ink by default; pass the hero's muted colour on a hero surface.
  final Color? unitColor;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final big = (style ?? Theme.of(context).textTheme.displayLarge)!.copyWith(color: color ?? c.ink);
    final space = text.indexOf(' ');
    final unit = space < 0 ? '' : text.substring(0, space + 1);
    final figure = space < 0 ? text : text.substring(space + 1);
    return FittedBox(
      fit: BoxFit.scaleDown,
      alignment: AlignmentDirectional.centerStart,
      child: Text.rich(
        TextSpan(
          children: [
            if (unit.isNotEmpty)
              TextSpan(
                text: unit,
                style: big
                    .copyWith(fontSize: (big.fontSize ?? 48) * 0.38, letterSpacing: 0, color: unitColor ?? c.inkMuted)
                    .weighted(FontWeight.w500),
              ),
            TextSpan(text: figure),
          ],
        ),
        style: big,
        maxLines: 1,
      ),
    );
  }
}

/// A quick action on a hero surface: an icon over a word in a tonal tile (a light wash of the hero's own colour). 48 dp
/// tall at the least; at large text sizes it becomes a pill with the icon beside the word, so the word is never shrunk.
class GlassChip extends StatelessWidget {
  const GlassChip({super.key, required this.icon, required this.label, required this.onPressed, this.stacked = true});

  final IconData icon;
  final String label;
  final VoidCallback? onPressed;

  /// Icon over word (a tile); false for icon beside word (a pill).
  final bool stacked;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme;
    final disc = Icon(icon, size: 24, color: c.onHero);
    final word = Text(label, textAlign: TextAlign.center);
    return _button(c, t, disc, word);
  }

  Widget _button(AppColors c, TextTheme t, Widget disc, Widget word) {
    return TextButton(
      style: TextButton.styleFrom(
        backgroundColor: c.glass,
        foregroundColor: c.onHero,
        minimumSize: const Size(Breakpoints.minTouch, Breakpoints.minTouch),
        padding: stacked
            ? const EdgeInsets.symmetric(horizontal: Space.sm, vertical: Space.md)
            : const EdgeInsets.fromLTRB(Space.sm, Space.xs, Space.lg, Space.xs),
        shape: stacked
            ? RoundedRectangleBorder(
                borderRadius: BorderRadius.circular(Radii.lg),
                side: BorderSide(color: c.glassBorder),
              )
            : StadiumBorder(side: BorderSide(color: c.glassBorder)),
        textStyle: t.labelLarge?.copyWith(fontWeight: FontWeight.w600),
      ),
      onPressed: onPressed,
      child: stacked
          ? Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                ExcludeSemantics(child: disc),
                const SizedBox(height: Space.sm),
                word,
              ],
            )
          : Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                ExcludeSemantics(child: disc),
                const SizedBox(width: Space.sm),
                Flexible(child: word),
              ],
            ),
    );
  }
}

/// Quick actions side by side as equal tonal tiles; at large text sizes they wrap as pills instead.
class GlassChipRow extends StatelessWidget {
  const GlassChipRow({super.key, required this.chips});

  /// (icon, label, action) for each chip.
  final List<(IconData, String, VoidCallback?)> chips;

  @override
  Widget build(BuildContext context) {
    final large = MediaQuery.textScalerOf(context).scale(Breakpoints.minTouch) > Breakpoints.minTouch * 1.3;
    if (large) {
      return Wrap(
        spacing: Space.sm,
        runSpacing: Space.sm,
        children: [for (final (i, l, a) in chips) GlassChip(icon: i, label: l, onPressed: a, stacked: false)],
      );
    }
    return Row(
      children: [
        for (final (n, (i, l, a)) in chips.indexed) ...[
          if (n > 0) const SizedBox(width: Space.sm),
          Expanded(
            child: GlassChip(icon: i, label: l, onPressed: a),
          ),
        ],
      ],
    );
  }
}

/// A small round icon button (Material's tonal icon button): on a card, or on a hero surface with [dark]. Always
/// carries a tooltip, which is also its label for screen readers.
class RoundIconButton extends StatelessWidget {
  const RoundIconButton({
    super.key,
    required this.icon,
    required this.tooltip,
    required this.onPressed,
    this.dark = false,
  });

  final IconData icon;
  final String tooltip;
  final VoidCallback? onPressed;

  /// On a hero surface: a light wash with a white icon.
  final bool dark;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    return IconButton(
      tooltip: tooltip,
      onPressed: onPressed,
      icon: Icon(icon, size: 22),
      style: IconButton.styleFrom(
        backgroundColor: dark ? c.glass : c.selected,
        foregroundColor: dark ? c.onHero : c.onSelected,
        minimumSize: const Size.square(Breakpoints.minTouch),
        side: dark ? BorderSide(color: c.glassBorder) : null,
        shape: const CircleBorder(),
      ),
    );
  }
}

/// A segmented toggle: a tonal track, the chosen segment a white pill with bold words, the others muted. Each
/// segment is a 48 dp button that screen readers hear as selected or not.
class PillToggle<T> extends StatelessWidget {
  const PillToggle({super.key, required this.segments, required this.selected, required this.onChanged});

  /// (value, label) for each segment.
  final List<(T, String)> segments;
  final T selected;

  /// Null disables the toggle.
  final ValueChanged<T>? onChanged;

  @override
  Widget build(BuildContext context) {
    final c = context.colors;
    final t = Theme.of(context).textTheme;
    final duration = context.reduceMotion ? Duration.zero : Motion.standard;
    return Container(
      padding: const EdgeInsets.all(Space.xs),
      decoration: BoxDecoration(color: c.surfaceMuted, borderRadius: BorderRadius.circular(Radii.full)),
      child: Row(
        children: [
          for (final (value, label) in segments)
            Expanded(
              child: Semantics(
                button: true,
                selected: value == selected,
                inMutuallyExclusiveGroup: true,
                enabled: onChanged != null,
                child: AnimatedContainer(
                  duration: duration,
                  curve: Motion.enter,
                  decoration: BoxDecoration(
                    color: value == selected ? c.surface : c.surface.withValues(alpha: 0),
                    borderRadius: BorderRadius.circular(Radii.full),
                    boxShadow: value == selected
                        ? [
                            BoxShadow(
                              color: c.shadow.withValues(alpha: 0.12),
                              blurRadius: 6,
                              offset: const Offset(0, 2),
                            ),
                          ]
                        : null,
                  ),
                  child: Material(
                    type: MaterialType.transparency,
                    shape: const StadiumBorder(),
                    clipBehavior: Clip.antiAlias,
                    child: InkWell(
                      onTap: onChanged == null || value == selected ? null : () => onChanged!(value),
                      child: ConstrainedBox(
                        constraints: const BoxConstraints(minHeight: Breakpoints.minTouch),
                        child: Center(
                          child: Padding(
                            padding: const EdgeInsets.symmetric(horizontal: Space.sm, vertical: Space.xs),
                            child: Text(
                              label,
                              textAlign: TextAlign.center,
                              style: t.labelLarge?.copyWith(
                                fontWeight: value == selected ? FontWeight.w700 : FontWeight.w500,
                                color: value == selected ? c.ink : c.inkMuted,
                              ),
                            ),
                          ),
                        ),
                      ),
                    ),
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }
}
