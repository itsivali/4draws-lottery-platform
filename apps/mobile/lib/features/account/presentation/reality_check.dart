import 'dart:async';

import 'package:clock/clock.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../app/providers.dart';
import '../../../core/auth/session_manager.dart';
import '../../../core/formatting/dates.dart';
import '../../../core/formatting/money.dart';
import '../application/account_providers.dart';
import '../domain/account_models.dart';

/// Reality checks (ADR 0046): while a signed-in player has the app open, it stops them every so often (an hour unless
/// they chose otherwise) to show how long they have played and what they spent on tickets and won since. A player may
/// turn the reminders off. Time in the background counts towards the session; a break of [newSessionAfter] or more
/// starts a new one.
class RealityCheckGate extends ConsumerStatefulWidget {
  const RealityCheckGate({super.key, required this.child});

  final Widget child;

  /// Away from the app this long, the player is back for a new session.
  static const newSessionAfter = Duration(minutes: 15);

  @override
  ConsumerState<RealityCheckGate> createState() => _RealityCheckGateState();
}

class _RealityCheckGateState extends ConsumerState<RealityCheckGate> with WidgetsBindingObserver {
  late final SessionManager _session = ref.read(sessionManagerProvider);
  DateTime? _start;
  DateTime? _awaySince;
  Timer? _timer;
  bool _showing = false;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _session.status.addListener(_onSession);
    _onSession();
  }

  void _onSession() {
    if (_session.status.value == SessionStatus.signedIn) {
      if (_start == null) _begin();
    } else {
      _timer?.cancel();
      _start = null;
    }
  }

  void _begin() {
    _start = clock.now();
    _schedule();
  }

  /// Minutes between reminders: an hour until the player's choice is known, 0 when they turned them off.
  int get _minutes => ref.read(realityCheckProvider).value?.intervalMinutes ?? 60;

  /// The next reminder falls on a whole number of intervals from the session's start; one already due fires now.
  void _schedule() {
    _timer?.cancel();
    final start = _start;
    if (start == null || _showing || _minutes == 0) return;
    final every = Duration(minutes: _minutes);
    final played = clock.now().difference(start);
    final due = every * (played.inMicroseconds ~/ every.inMicroseconds + 1);
    _timer = Timer(due - played, _remind);
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    switch (state) {
      case AppLifecycleState.resumed:
        final away = _awaySince;
        _awaySince = null;
        if (_start == null) return;
        if (away != null && clock.now().difference(away) >= RealityCheckGate.newSessionAfter) {
          _begin();
        } else {
          _schedule();
        }
      case AppLifecycleState.paused || AppLifecycleState.hidden:
        _awaySince ??= clock.now();
        _timer?.cancel();
      case AppLifecycleState.inactive || AppLifecycleState.detached:
        break;
    }
  }

  Future<void> _remind() async {
    final start = _start;
    if (!mounted || start == null || _showing || _minutes == 0) return;
    _showing = true;
    RealityCheck? figures;
    try {
      figures = await ref.read(accountRepositoryProvider).realityCheck(since: start);
    } on Object {
      figures = null; // the reminder still shows, without figures it could not get
    }
    if (!mounted || _start != start) {
      _showing = false;
      return;
    }
    final played = clock.now().difference(start);
    final safely = await showDialog<bool>(
      context: context,
      barrierDismissible: false,
      builder: (ctx) => _RealityCheckDialog(start: start, played: played, figures: figures),
    );
    _showing = false;
    if (!mounted) return;
    _schedule();
    if (safely == true) GoRouter.of(context).go('/account/limits');
  }

  @override
  void dispose() {
    _timer?.cancel();
    _session.status.removeListener(_onSession);
    WidgetsBinding.instance.removeObserver(this);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    // a new interval applies from now on, still counted from the session's start
    ref.listen(realityCheckProvider, (_, _) => _schedule());
    return widget.child;
  }
}

class _RealityCheckDialog extends StatelessWidget {
  const _RealityCheckDialog({required this.start, required this.played, required this.figures});

  final DateTime start;
  final Duration played;
  final RealityCheck? figures;

  static String _length(Duration d) {
    final h = d.inHours, m = d.inMinutes % 60;
    return [
      if (h > 0) h == 1 ? '1 hour' : '$h hours',
      if (m > 0 || h == 0) m == 1 ? '1 minute' : '$m minutes',
    ].join(' ');
  }

  @override
  Widget build(BuildContext context) {
    final spent = figures?.spentKes, won = figures?.wonKes;
    return AlertDialog(
      title: Text('You have played for ${_length(played)}'),
      content: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            spent == null || won == null
                ? 'Since ${formatEatTime(start)}. We could not get what you spent and won just now.'
                : 'Since ${formatEatTime(start)} you have spent ${formatKes(spent)} on tickets and won ${formatKes(won)}.',
          ),
        ],
      ),
      actions: [
        TextButton(onPressed: () => Navigator.pop(context, true), child: const Text('Play safely')),
        FilledButton(onPressed: () => Navigator.pop(context, false), child: const Text('Keep playing')),
      ],
    );
  }
}
