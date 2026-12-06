import 'package:flutter/services.dart';

/// The feedback moments the app uses (design-system MASTER.md §9). Widgets never call [HapticFeedback] directly.
enum HapticEvent {
  /// The server confirmed a money or state change (tickets issued, a top-up credited, a payout paid).
  confirmed,
}

abstract interface class Haptics {
  void play(HapticEvent event);
}

/// No device feedback: the web, tests, or devices without a motor.
class SilentHaptics implements Haptics {
  const SilentHaptics();

  @override
  void play(HapticEvent event) {}
}

/// The platform's own feedback primitives (iOS UIFeedbackGenerator, Android HapticFeedbackConstants). The operating
/// system decides how, or whether, they are felt; nothing here assumes they always are.
class PlatformHaptics implements Haptics {
  const PlatformHaptics();

  @override
  void play(HapticEvent event) {
    final Future<void> f = switch (event) {
      HapticEvent.confirmed => HapticFeedback.lightImpact(),
    };
    f.ignore(); // feedback is best effort; a platform that cannot vibrate must never break a purchase
  }
}

/// Feedback only while the player's *Haptics* setting is on. The setting never touches an outcome.
class GatedHaptics implements Haptics {
  const GatedHaptics(this.inner, {required this.enabled});

  final Haptics inner;
  final bool Function() enabled;

  @override
  void play(HapticEvent event) {
    if (enabled()) inner.play(event);
  }
}

Haptics hapticsForPlatform({required bool isWeb, required bool Function() enabled}) =>
    isWeb ? const SilentHaptics() : GatedHaptics(const PlatformHaptics(), enabled: enabled);
