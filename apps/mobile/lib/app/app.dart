import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/auth/session_manager.dart';
import '../core/input/text_focus.dart';
import '../features/account/application/account_providers.dart';
import '../features/draws/application/draws_providers.dart';
import '../features/tickets/application/mpesa_purchase.dart';
import '../features/tickets/application/purchase_controller.dart';
import '../features/tickets/application/tickets_providers.dart';
import '../features/wallet/application/money_flows.dart';
import '../features/wallet/application/wallet_providers.dart';
import 'connectivity_strip.dart';
import 'providers.dart';
import 'router.dart';
import 'theme/theme.dart';

class LotteryApp extends ConsumerStatefulWidget {
  const LotteryApp({super.key});

  @override
  ConsumerState<LotteryApp> createState() => _LotteryAppState();
}

class _LotteryAppState extends ConsumerState<LotteryApp> with WidgetsBindingObserver {
  late final SessionManager _session = ref.read(sessionManagerProvider);
  SessionStatus? _last;

  @override
  void initState() {
    super.initState();
    _session.status.addListener(_onSession);
    WidgetsBinding.instance.addObserver(this);
  }

  /// A new session never sees the previous one's data, nor its unfinished ticket purchase or money request.
  void _onSession() {
    final s = _session.status.value;
    if (s == _last) return;
    _last = s;
    if (s == SessionStatus.signedIn || s == SessionStatus.signedOut) {
      ref
        ..invalidate(accountProvider)
        ..invalidate(currentUserIdProvider)
        ..invalidate(ticketConfigProvider)
        ..invalidate(myTicketsProvider)
        ..invalidate(ticketProvider)
        ..invalidate(walletStatementProvider)
        ..invalidate(topUpsProvider)
        ..invalidate(payoutsProvider)
        ..invalidate(limitsProvider)
        ..invalidate(myEntriesProvider)
        ..invalidate(drawsProvider)
        ..invalidate(drawProvider)
        ..invalidate(purchaseControllerProvider)
        ..invalidate(topUpFlowProvider)
        ..invalidate(mpesaPurchaseFlowProvider)
        ..invalidate(withdrawFlowProvider);
    }
  }

  /// Back from the background (an M-Pesa prompt, a phone call): what the server may have settled meanwhile is
  /// re-read, and a money request still being followed asks again now rather than when its paused timer fires.
  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.paused && ref.exists(paymentEventsProvider)) {
      ref.read(paymentEventsProvider).pause(); // the system would cut the stream in the background anyway
    }
    if (state != AppLifecycleState.resumed) return;
    reconnectFocusedTextField(); // the web drops the field's input while the window is away
    if (_session.status.value != SessionStatus.signedIn) return;
    refreshAll(ref);
    // the payment stream reconnects if a top-up is being followed; its snapshot catches up on what was missed
    if (ref.exists(paymentEventsProvider)) ref.read(paymentEventsProvider).resume();
    if (ref.exists(topUpFlowProvider)) ref.read(topUpFlowProvider).flow.resume();
    if (ref.exists(mpesaPurchaseFlowProvider)) ref.read(mpesaPurchaseFlowProvider).flow.resume();
    if (ref.exists(withdrawFlowProvider)) ref.read(withdrawFlowProvider).flow.resume();
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _session.status.removeListener(_onSession);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => MaterialApp.router(
    title: '4draws',
    debugShowCheckedModeBanner: false,
    theme: buildTheme(),
    routerConfig: ref.watch(routerProvider),
  );
}

/// Shown when the build was made without a usable API_BASE_URL: fail closed rather than guess a server.
class ConfigErrorApp extends StatelessWidget {
  const ConfigErrorApp({super.key});

  @override
  Widget build(BuildContext context) => MaterialApp(
    theme: buildTheme(),
    home: const Scaffold(
      body: Center(
        child: Padding(
          padding: EdgeInsets.all(24),
          child: Text(
            'This build has no server configured. Build it with --dart-define=API_BASE_URL=https://… (http only for localhost).',
            textAlign: TextAlign.center,
          ),
        ),
      ),
    ),
  );
}
