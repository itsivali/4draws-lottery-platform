import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:lottery_mobile/app/providers.dart';
import 'package:lottery_mobile/app/router.dart';
import 'package:lottery_mobile/core/platform/haptics.dart';
import 'package:lottery_mobile/features/wallet/application/wallet_providers.dart';

import '../support/app_harness.dart';
import '../support/fake_backend.dart';
import '../support/fonts.dart';
import '../support/journeys.dart';

Future<void> goToTickets(WidgetTester t) async {
  await t.tap(find.text('Tickets').last);
  await t.pumpAndSettle();
}

Future<void> buyOne(WidgetTester t) async {
  await tapVisible(t, find.widgetWithText(FilledButton, 'Buy a ticket · KES 50'));
  await t.pumpAndSettle();
  expect(find.text('Buy a ticket for KES 50?'), findsOneWidget, reason: 'the price is confirmed before any purchase');
  await t.tap(find.widgetWithText(FilledButton, 'Buy for KES 50'));
  await t.pump();
}

void main() {
  setUpAll(loadAppFonts);

  testWidgets('signing in lands on Home with the confirmed balance', (t) async {
    final backend = FakeBackend(balance: 1250);
    await pumpApp(t, backend, signedIn: false);
    expect(find.text('Good to see you'), findsOneWidget);
    await t.enterText(find.widgetWithText(TextFormField, 'M-Pesa phone number'), '0712345678');
    await t.enterText(find.widgetWithText(TextFormField, 'Password'), 'correct horse battery');
    await t.tap(find.widgetWithText(FilledButton, 'Sign in'));
    await t.pumpAndSettle();
    expect(find.text('KES 1,250'), findsOneWidget);
    expect(find.text('Confirmed balance'), findsOneWidget);
  });

  testWidgets('a wrong password shows the server message and stays on sign-in', (t) async {
    await pumpApp(t, FakeBackend(), signedIn: false);
    await t.enterText(find.widgetWithText(TextFormField, 'M-Pesa phone number'), '0712345678');
    await t.enterText(find.widgetWithText(TextFormField, 'Password'), 'not the password');
    await t.tap(find.widgetWithText(FilledButton, 'Sign in'));
    await t.pumpAndSettle();
    expect(find.text('Invalid phone number or password'), findsOneWidget);
  });

  testWidgets('a purchase: price confirmed, the server numbers the ticket and enters it in four draws', (t) async {
    final backend = FakeBackend();
    final h = await pumpApp(t, backend);
    await goToTickets(t);
    expect(find.text('KES 50 a ticket'), findsOneWidget);
    // what a ticket is, in one card: no money on it, and none of the jackpots' balances on this page
    expect(find.text('One ticket. Four draws. Four raffle numbers.'), findsOneWidget);
    expect(find.text('Four jackpots, one ticket'), findsNothing, reason: 'the indigo jackpot panel is gone');
    expect(find.text('KES 420,000'), findsNothing, reason: 'jackpot balances are on the Draws page');
    expect(find.textContaining('+KES 5 a ticket'), findsNothing);
    expect(find.textContaining('Charity'), findsNothing, reason: 'players see only what goes into the jackpots');
    expect(find.text('No entry yet'), findsNWidgets(4), reason: 'no ticket yet in any of the four draws');
    await buyOne(t);
    await pumpUntilFound(t, find.text('Ticket bought'));
    final number = FakeBackend.numberFor(1);
    expect(find.text(number), findsWidgets);
    expect(find.textContaining('Paid KES 50 from your wallet · balance now KES 950'), findsOneWidget);
    expect(backend.tickets, hasLength(1));
    expect(backend.balance, 950);
    expect(h.haptics.events, [HapticEvent.confirmed]);
    expect(find.text('YOUR FOUR RAFFLE NUMBERS'), findsOneWidget, reason: 'the confirmation is the full ticket');
    expect(find.text('UNIQUE TICKET NUMBER'), findsOneWidget);
    expect(find.text('Your ticket is in the draws'), findsNothing, reason: 'no big green panel');
    await t.pumpAndSettle();
    expect(find.text("You're in"), findsNWidgets(4), reason: 'the new ticket is an entry in all four draws');

    // the jackpots are on the Draws page: the amounts only, not what a ticket adds to each
    await t.tap(find.text('Draws').last);
    await t.pumpAndSettle();
    expect(find.text('Jackpots'), findsOneWidget);
    expect(find.text('KES 420,000'), findsOneWidget, reason: 'the four jackpots are shown as the server reports them');
    expect(find.textContaining('a ticket'), findsNothing, reason: 'no ticket-price allocation on the jackpots');
    expect(find.textContaining('Charity'), findsNothing);
  });

  testWidgets('several tickets in one purchase, one charge', (t) async {
    final backend = FakeBackend();
    await pumpApp(t, backend);
    await goToTickets(t);
    await tapVisible(t, find.byTooltip('One more'));
    await t.tap(find.byTooltip('One more'));
    await t.pump();
    await tapVisible(t, find.widgetWithText(FilledButton, 'Buy 3 tickets · KES 150'));
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Buy for KES 150'));
    await pumpUntilFound(t, find.text('3 tickets bought'));
    expect(backend.countPurchaseRequests(), 1);
    expect(backend.balance, 850);
    expect(backend.tickets.map((t) => t['ticket_number']).toSet(), hasLength(3), reason: 'every number is different');
    await t.pumpAndSettle();
  });

  testWidgets('a lost answer is settled with the same key: one purchase, one charge', (t) async {
    final backend = FakeBackend()..loseNextPurchaseAnswer = true;
    await pumpApp(t, backend);
    await goToTickets(t);
    await buyOne(t);
    await pumpUntilFound(t, find.text("We're checking whether your purchase went through"));
    await pumpUntilFound(t, find.text('Ticket bought'));
    expect(find.textContaining('confirmed this after the connection dropped'), findsOneWidget);
    expect(backend.tickets, hasLength(1));
    expect(backend.balance, 950);
    final keys = backend.requests
        .where((r) => r.method == 'POST' && r.url.path == '/v1/tickets')
        .map((r) => r.headers['Idempotency-Key'])
        .toSet();
    expect(keys, hasLength(1));
    await t.pumpAndSettle();
  });

  testWidgets('an unconfirmed number turns the button off and says why', (t) async {
    await pumpApp(t, FakeBackend(phoneVerified: false));
    await goToTickets(t);
    expect(find.text('Confirm your number with a first top-up'), findsOneWidget);
    final button = t.widget<FilledButton>(find.widgetWithText(FilledButton, 'Buy a ticket · KES 50'));
    expect(button.onPressed, isNull);
  });

  testWidgets('an unverified ID does not stop a purchase; Home suggests verifying before a withdrawal', (t) async {
    await pumpApp(t, FakeBackend(kyc: 'none'));
    expect(find.text('Verify your identity before you withdraw'), findsOneWidget);
    await goToTickets(t);
    final button = t.widget<FilledButton>(find.widgetWithText(FilledButton, 'Buy a ticket · KES 50'));
    expect(button.onPressed, isNotNull);
  });

  testWidgets('with too little in the wallet the ticket is bought in one step: M-Pesa pays what is short', (t) async {
    final backend = FakeBackend(balance: 0)..topUpPendingPolls = 2;
    final h = await pumpApp(t, backend, size: const Size(390, 1800));
    await goToTickets(t);
    expect(find.widgetWithText(FilledButton, 'Buy a ticket · KES 50'), findsNothing);
    await tapVisible(t, find.widgetWithText(FilledButton, 'Buy with M-Pesa · KES 50'));
    await t.pumpAndSettle();
    expect(find.text('Buy a ticket for KES 50?'), findsOneWidget, reason: 'the price is confirmed first');
    expect(find.textContaining('0712 345 678'), findsWidgets, reason: 'the prompt goes to the account number');
    await t.tap(find.widgetWithText(FilledButton, 'Send M-Pesa prompt'));
    await t.pump();
    await t.pump();
    expect(find.textContaining('Approve the M-Pesa prompt on your phone.'), findsOneWidget);
    expect(backend.tickets, isEmpty, reason: 'nothing is bought before M-Pesa confirms the payment');
    await pumpUntilFound(t, find.text('Ticket bought'), step: const Duration(milliseconds: 500));
    expect(backend.tickets, hasLength(1));
    expect(
      find.text(backend.tickets.single['ticket_number']! as String),
      findsWidgets,
      reason: 'its number shows at once',
    );
    expect(backend.balance, 0, reason: 'the KES 50 paid for the ticket');
    expect(backend.countPurchaseRequests(), 0, reason: 'the server bought it with the payment; the app asked once');
    expect(h.haptics.events.where((e) => e == HapticEvent.confirmed), hasLength(1));
    await tapVisible(t, find.widgetWithText(FilledButton, 'Done'));
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(TextButton, 'My tickets'));
    await t.pumpAndSettle();
    expect(
      find.text(backend.tickets.single['ticket_number']! as String),
      findsWidgets,
      reason: 'and it is in My tickets',
    );
  });

  testWidgets('with some money in the wallet M-Pesa is asked only for the rest, at least the smallest top-up', (
    t,
  ) async {
    final backend = FakeBackend(balance: 45);
    await pumpApp(t, backend);
    await goToTickets(t);
    expect(
      find.widgetWithText(FilledButton, 'Buy with M-Pesa · KES 10'),
      findsOneWidget,
      reason: 'short by 5, minimum 10',
    );
    expect(find.textContaining('Your wallet has KES 45.'), findsOneWidget);
  });

  testWidgets('a paid order the server could not buy says why and that the money is in the wallet', (t) async {
    final backend = FakeBackend(balance: 0)
      ..topUpPendingPolls = 1
      ..ticketsToday = 49;
    await pumpApp(t, backend, size: const Size(390, 1800));
    await goToTickets(t);
    await tapVisible(t, find.widgetWithText(FilledButton, 'Buy with M-Pesa · KES 50'));
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Send M-Pesa prompt'));
    await t.pump();
    backend.ticketsToday = 50; // reached on another device before M-Pesa confirmed
    await pumpUntilFound(t, find.text('Paid · ticket not bought'), step: const Duration(milliseconds: 500));
    expect(find.textContaining("Today's ticket limit was reached"), findsOneWidget);
    expect(find.textContaining('is in your wallet'), findsOneWidget);
    expect(backend.balance, 50);
  });

  testWidgets('at the daily limit the button is off', (t) async {
    final backend = FakeBackend()..ticketsToday = 50;
    await pumpApp(t, backend);
    await goToTickets(t);
    expect(find.textContaining('0 of 50 left today'), findsOneWidget);
    final button = t.widget<FilledButton>(find.widgetWithText(FilledButton, 'Buy a ticket · KES 50'));
    expect(button.onPressed, isNull);
  });

  testWidgets('a spending limit set in the app stops a purchase over it and says what is left', (t) async {
    final backend = FakeBackend();
    final h = await pumpApp(t, backend);
    h.container.read(routerProvider).go('/account/limits');
    await t.pumpAndSettle();
    await tapVisible(t, find.bySemanticsLabel('Change daily spending limit'));
    await t.pumpAndSettle();
    expect(find.text('Daily spending limit'), findsOneWidget);
    await t.enterText(find.byType(TextField), '100');
    await t.tap(find.widgetWithText(FilledButton, 'Save'));
    await t.pumpAndSettle();
    expect(backend.spendLimits, {'daily': 100});
    expect(find.textContaining('KES 100'), findsWidgets);

    await goToTickets(t);
    await tapVisible(t, find.byTooltip('One more'));
    await t.tap(find.byTooltip('One more'));
    await t.pump();
    await tapVisible(t, find.widgetWithText(FilledButton, 'Buy 3 tickets · KES 150'));
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Buy for KES 150'));
    await pumpUntilFound(t, find.text('This purchase would go over your daily spending limit'));
    expect(find.textContaining('you can still spend KES 100'), findsOneWidget);
    expect(find.widgetWithText(OutlinedButton, 'See my limits'), findsOneWidget);
    expect(backend.tickets, isEmpty);
    expect(backend.balance, 1000);
    await t.pumpAndSettle();
  });

  testWidgets('a failed top-up says why, in M-Pesa\'s terms', (t) async {
    final backend = FakeBackend()
      ..topUpOutcome = 'failed'
      ..topUpReason = 'no_answer';
    await pumpApp(t, backend, size: const Size(390, 1600));
    await t.tap(find.text('Wallet').last);
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Top up'));
    await t.pumpAndSettle();
    await t.enterText(find.widgetWithText(TextFormField, 'Amount'), '500');
    await t.tap(find.widgetWithText(FilledButton, 'Continue'));
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Send M-Pesa prompt'));
    await pumpUntilFound(t, find.text('Not completed'), step: const Duration(milliseconds: 500));
    expect(find.textContaining('was not answered in time, or did not reach your phone'), findsOneWidget);
    expect(find.textContaining('Usually nothing was taken'), findsNothing);
    expect(backend.balance, 1000);
    await t.pumpAndSettle();
  });

  testWidgets('the bell shows unread notices; opening them marks them read; a kind can be switched off', (t) async {
    final backend = FakeBackend()
      ..notices.addAll([
        {
          'id': '0192f000-0000-7000-8000-000000000002',
          'kind': 'draw_day',
          'title': 'The daily draw of Mon 26 Oct 2026 is about to start',
          'body': 'The officials are about to draw the numbers. Your raffle numbers: 12, 40.',
          'data': {
            'draw_id': 'd1',
            'numbers': [12, 40],
          },
          'created_at': '2026-10-26T09:00:00+03:00',
          'read_at': null,
        },
        {
          'id': '0192f000-0000-7000-8000-000000000001',
          'kind': 'tickets',
          'title': 'Your raffle numbers',
          'body': 'Ticket 7K3M-9XQ2-4HTV:\n• Daily draw of Mon 26 Oct 2026: raffle number 12',
          'data': {'purchase_id': 'p1'},
          'created_at': '2026-10-26T08:00:00+03:00',
          'read_at': null,
        },
      ]);
    final h = await pumpApp(t, backend, size: const Size(390, 1600));
    h.container.read(routerProvider).go('/home');
    await t.pumpAndSettle();
    expect(find.byTooltip('Notifications, 2 unread'), findsOneWidget);
    await t.tap(find.byTooltip('Notifications, 2 unread'));
    await t.pumpAndSettle();
    expect(find.text('The daily draw of Mon 26 Oct 2026 is about to start'), findsOneWidget);
    expect(find.textContaining('raffle number 12'), findsOneWidget);
    expect(find.text('See the draw'), findsOneWidget);
    expect(find.text('See my tickets'), findsOneWidget);
    expect(backend.notices.every((n) => n['read_at'] != null), isTrue);

    await t.tap(find.byTooltip('Notification settings'));
    await t.pumpAndSettle();
    expect(find.text('Draw about to start'), findsOneWidget);
    await t.tap(find.byType(Switch).at(1));
    await t.pumpAndSettle();
    expect(backend.noticePreferences['draw_day'], isFalse);
    expect(backend.noticePreferences['tickets'], isTrue);
  });

  testWidgets('a player makes a complaint, sees its reference and our reply, and answers', (t) async {
    final backend = FakeBackend();
    final h = await pumpApp(t, backend, size: const Size(390, 1600));
    h.container.read(routerProvider).go('/account/complaints');
    await t.pumpAndSettle();
    expect(find.text('You have not made a complaint.'), findsOneWidget);
    await t.tap(find.widgetWithText(FilledButton, 'Make a complaint'));
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Send complaint'));
    await t.pumpAndSettle();
    expect(find.text('Choose what it is about'), findsOneWidget);
    expect(backend.complaints, isEmpty);
    await t.tap(find.text('What is it about?'));
    await t.pumpAndSettle();
    await t.tap(find.text('A top-up or payment').last);
    await t.pumpAndSettle();
    await t.enterText(find.widgetWithText(TextFormField, 'In a few words'), 'Top-up not credited');
    await t.enterText(find.widgetWithText(TextFormField, 'What happened'), 'I paid KES 50 and got no ticket money');
    await t.enterText(
      find.widgetWithText(TextFormField, 'M-Pesa receipt, ticket number or draw (optional)'),
      'UJT6YBR9IQ',
    );
    await t.tap(find.widgetWithText(FilledButton, 'Send complaint'));
    await t.pumpAndSettle();
    final sent = backend.complaints.values.single;
    expect((sent['category'], sent['related']), ('payment', 'UJT6YBR9IQ'));
    expect(find.textContaining('C-2026-00001'), findsWidgets);
    expect(find.text('Received'), findsOneWidget);

    // the team asks for the M-Pesa message; the player answers
    (sent['events']! as List).add({
      'id': 2,
      'kind': 'reply',
      'body': 'Please send the M-Pesa message',
      'to_player': true,
      'actor': '4draws',
      'at': '2026-10-26T10:30:00+03:00',
    });
    sent['status'] = 'awaiting_player';
    await t.drag(find.byType(Scrollable).first, const Offset(0, 400));
    await t.pumpAndSettle();
    expect(find.text('Waiting for your answer'), findsOneWidget);
    expect(find.text('Please send the M-Pesa message'), findsOneWidget);
    await t.enterText(find.widgetWithText(TextField, 'Your message'), 'UJT6YBR9IQ Confirmed. Ksh50.00 sent');
    await t.tap(find.widgetWithText(FilledButton, 'Send'));
    await t.pumpAndSettle();
    expect(sent['status'], 'acknowledged');
    expect(find.text('UJT6YBR9IQ Confirmed. Ksh50.00 sent'), findsOneWidget);
  });

  testWidgets('a daily play-time limit is chosen on Play safely and shows the time used today (ADR 0064)', (t) async {
    final backend = FakeBackend();
    final h = await pumpApp(t, backend);
    h.container.read(routerProvider).go('/account/limits');
    await t.pumpAndSettle();
    await t.scrollUntilVisible(find.text('Daily play time'), 300, scrollable: find.byType(Scrollable).first);
    expect(find.text('Today: 12 minutes active · no limit'), findsOneWidget);
    await tapVisible(t, find.byTooltip('Limit my play time to 1 hour a day'));
    await t.pumpAndSettle();
    expect(backend.sessionMinutes, 60);
    expect(find.text('Play-time limit saved'), findsOneWidget);
    expect(find.text('Today: 12 minutes of 1 hour'), findsOneWidget);
  });

  testWidgets('a loss limit counts prizes won and stops a purchase that could go over it', (t) async {
    final backend = FakeBackend()
      ..ticketsToday = 4
      ..wonToday = 100; // KES 200 spent less KES 100 won: KES 100 lost today
    final h = await pumpApp(t, backend);
    h.container.read(routerProvider).go('/account/limits');
    await t.pumpAndSettle();
    await tapVisible(t, find.bySemanticsLabel('Change daily loss limit'));
    await t.pumpAndSettle();
    expect(find.text('Daily loss limit'), findsOneWidget);
    expect(find.text('Most you can lose'), findsOneWidget);
    await t.enterText(find.byType(TextField), '150');
    await t.tap(find.widgetWithText(FilledButton, 'Save'));
    await t.pumpAndSettle();
    expect(backend.lossLimits, {'daily': 150});
    expect(backend.spendLimits, isEmpty);

    await goToTickets(t);
    await tapVisible(t, find.byTooltip('One more'));
    await t.pump();
    await tapVisible(t, find.widgetWithText(FilledButton, 'Buy 2 tickets · KES 100'));
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Buy for KES 100'));
    await pumpUntilFound(t, find.text('This purchase could take you over your daily loss limit'));
    expect(find.textContaining('you can spend KES 50 more'), findsOneWidget);
    expect(find.widgetWithText(OutlinedButton, 'See my limits'), findsOneWidget);
    expect(backend.tickets, isEmpty);
    await t.pumpAndSettle();
  });

  testWidgets('the reminder can be spaced out or turned off, and off means no reminder comes', (t) async {
    final backend = FakeBackend();
    final h = await pumpApp(t, backend);
    // the reminder's chips: the play-time card above has chips with the same words, so the reminder's is the last
    Finder reminder(String label) => find.widgetWithText(ChoiceChip, label).last;
    h.container.read(routerProvider).go('/account/limits');
    await t.pumpAndSettle();
    await t.scrollUntilVisible(find.text('Reminders'), 300, scrollable: find.byType(Scrollable).first);
    final hour = reminder('1 hour');
    await t.ensureVisible(hour);
    await t.pumpAndSettle();
    expect(t.widget<ChoiceChip>(hour).selected, isTrue);
    expect(find.textContaining('or turn it off'), findsOneWidget);
    await tapVisible(t, reminder('30 minutes'));
    await t.pumpAndSettle();
    expect(backend.realityCheckMinutes, 30);
    expect(t.widget<ChoiceChip>(reminder('30 minutes')).selected, isTrue);
    expect(find.text('Reminder saved'), findsOneWidget);
    await t.pumpAndSettle(const Duration(seconds: 5));

    await tapVisible(t, reminder('Off'));
    await t.pumpAndSettle();
    expect(backend.realityCheckMinutes, 0);
    expect(t.widget<ChoiceChip>(reminder('Off')).selected, isTrue);
    expect(find.text('Reminders turned off'), findsOneWidget);
    await t.pump(const Duration(hours: 3));
    await t.pumpAndSettle();
    expect(find.textContaining('You have played for'), findsNothing);
    expect(backend.realityCheckSince, isEmpty);

    // turned back on, the reminders count from the session's start again
    await tapVisible(t, reminder('15 minutes'));
    await t.pumpAndSettle();
    await t.pump(const Duration(minutes: 15));
    await pumpUntilFound(t, find.textContaining('You have played for 3 hours'));
    await t.tap(find.widgetWithText(FilledButton, 'Keep playing'));
    await t.pumpAndSettle();
  });

  testWidgets('every interval the app shows how long the player has played and what they spent and won', (t) async {
    final backend = FakeBackend()..realityCheckMinutes = 15;
    await pumpApp(t, backend);
    await goToTickets(t);
    await buyOne(t);
    await pumpUntilFound(t, find.text('Ticket bought'));
    await t.pumpAndSettle();
    expect(find.textContaining('You have played for'), findsNothing);

    await t.pump(const Duration(minutes: 15));
    await pumpUntilFound(t, find.text('You have played for 15 minutes'));
    expect(find.textContaining('you have spent KES 50 on tickets and won KES 0'), findsOneWidget);
    expect(backend.realityCheckSince, hasLength(1));
    await t.tap(find.widgetWithText(FilledButton, 'Keep playing'));
    await t.pumpAndSettle();
    expect(find.textContaining('You have played for'), findsNothing);

    // the next one comes a whole interval after the session began; Play safely opens the limits
    await t.pump(const Duration(minutes: 15));
    await pumpUntilFound(t, find.text('You have played for 30 minutes'));
    await t.tap(find.widgetWithText(TextButton, 'Play safely'));
    await t.pumpAndSettle();
    expect(find.text('Loss limits'), findsOneWidget);

    // fifteen minutes or more away starts a new session
    t.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
    t.binding.handleAppLifecycleStateChanged(AppLifecycleState.hidden);
    t.binding.handleAppLifecycleStateChanged(AppLifecycleState.paused);
    await t.pump(const Duration(minutes: 20));
    t.binding.handleAppLifecycleStateChanged(AppLifecycleState.hidden);
    t.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
    t.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
    await t.pumpAndSettle();
    expect(find.textContaining('You have played for'), findsNothing);
    await t.pump(const Duration(minutes: 15));
    await pumpUntilFound(t, find.text('You have played for 15 minutes'));
    expect(backend.realityCheckSince, hasLength(3));
    await t.tap(find.widgetWithText(FilledButton, 'Keep playing'));
    await t.pumpAndSettle();
  });

  testWidgets('My tickets lists the numbers; a ticket shows its four draws', (t) async {
    final backend = FakeBackend();
    await pumpApp(t, backend);
    await goToTickets(t);
    await buyOne(t);
    await pumpUntilFound(t, find.text('Ticket bought'));
    await t.pumpAndSettle();
    await tapVisible(t, find.widgetWithText(TextButton, 'All my tickets'));
    await t.pumpAndSettle();
    final number = FakeBackend.numberFor(1);
    expect(find.text(number), findsWidgets);
    await tapVisible(t, find.text(number).first);
    await t.pumpAndSettle();
    for (final d in ['Daily', 'Weekly', 'Monthly', 'Quarterly']) {
      expect(find.textContaining(d), findsWidgets, reason: d);
    }
  });

  testWidgets('the create-account address opens the sign-up form directly, under its own title', (t) async {
    final h = await pumpApp(t, FakeBackend(), signedIn: false);
    h.container.read(routerProvider).go('/create-account');
    await t.pumpAndSettle();
    expect(find.text('Join 4draws'), findsOneWidget);
    expect(find.widgetWithText(TextFormField, 'First name'), findsOneWidget);
    expect(find.widgetWithText(FilledButton, 'Create account'), findsOneWidget);
    expect(find.text('Good to see you'), findsNothing);
    expect(find.byWidgetPredicate((w) => w is Title && w.title == 'Create account · 4draws'), findsOneWidget);
  });

  testWidgets('a top-up stays pending until the server confirms it, then the balance updates', (t) async {
    final backend = FakeBackend(balance: 0)..topUpPendingPolls = 2;
    final h = await pumpApp(t, backend);
    await t.tap(find.text('Wallet').last);
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Top up'));
    await t.pumpAndSettle();
    await t.enterText(find.widgetWithText(TextFormField, 'Amount'), '500');
    await t.tap(find.widgetWithText(FilledButton, 'Continue'));
    await t.pumpAndSettle();
    expect(find.textContaining('0712 345 678'), findsWidgets, reason: 'the prompt goes to the account number');
    expect(find.textContaining('the full amount'), findsOneWidget, reason: 'top-ups are not taxed');
    expect(find.textContaining('excise'), findsNothing);
    await t.tap(find.widgetWithText(FilledButton, 'Send M-Pesa prompt'));
    await t.pump();
    await t.pump();
    expect(find.textContaining('Approve the M-Pesa prompt on your phone.'), findsOneWidget);
    expect(backend.balance, 0, reason: 'nothing is credited before confirmation');
    expect(h.haptics.events, isNot(contains(HapticEvent.confirmed)));
    await pumpUntilFound(t, find.text('Credited'), step: const Duration(milliseconds: 500));
    expect(h.haptics.events.where((e) => e == HapticEvent.confirmed), hasLength(1));
    await tapVisible(t, find.widgetWithText(FilledButton, 'Back to wallet'));
    await t.pumpAndSettle();
    expect(find.text('KES 500'), findsWidgets, reason: 'the whole top-up is credited');
  });

  Future<void> startTopUp(WidgetTester t, FakeBackend backend) async {
    await t.tap(find.text('Wallet').last);
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Top up'));
    await t.pumpAndSettle();
    await t.enterText(find.widgetWithText(TextFormField, 'Amount'), '500');
    await t.tap(find.widgetWithText(FilledButton, 'Continue'));
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Send M-Pesa prompt'));
    for (var i = 0; i < 10; i++) {
      await t.pump(const Duration(milliseconds: 100));
    }
  }

  int statusReads(FakeBackend b) => b.requests
      .where((r) => r.method == 'GET' && r.url.path.startsWith('/v1/payments/') && r.url.path != '/v1/payments/events')
      .length;

  testWidgets('with the live stream a top-up is credited as M-Pesa confirms it, without waiting for a poll', (t) async {
    final backend = FakeBackend(balance: 0)
      ..liveEvents = true
      ..topUpPendingPolls = null; // only the stream can settle it
    await pumpApp(t, backend, size: const Size(390, 1600));
    await startTopUp(t, backend);
    expect(backend.eventConnections, 1, reason: 'the stream opens while the top-up is followed');
    expect(find.textContaining('Waiting for M-Pesa'), findsNothing);
    final reads = statusReads(backend);
    backend.settleTopUpLive(backend.topUps.keys.single);
    await t.pump();
    await t.pump(const Duration(milliseconds: 100));
    expect(find.text('Credited'), findsOneWidget);
    expect(statusReads(backend), reads, reason: 'the credit came from the stream, not a poll');
    expect(backend.balance, 500);
    await tapVisible(t, find.widgetWithText(FilledButton, 'Back to wallet'));
    await t.pumpAndSettle();
    expect(backend.openStreams, 0, reason: 'nothing followed, nothing streamed');
  });

  testWidgets('a dropped stream reconnects and its snapshot brings what happened meanwhile', (t) async {
    final backend = FakeBackend(balance: 0)
      ..liveEvents = true
      ..topUpPendingPolls = null;
    await pumpApp(t, backend, size: const Size(390, 1600));
    await startTopUp(t, backend);
    backend.dropStreams(); // a deploy restarts the server
    await t.pump();
    backend.settleTopUpLive(backend.topUps.keys.single); // confirmed while no stream was open
    await t.pump(const Duration(seconds: 2)); // the app reconnects after a short wait
    await t.pump(const Duration(milliseconds: 100));
    expect(backend.eventConnections, 2);
    expect(find.text('Credited'), findsOneWidget);
    await tapVisible(t, find.widgetWithText(FilledButton, 'Back to wallet'));
    await t.pumpAndSettle();
  });

  testWidgets('a top-up M-Pesa never confirms says so, is not left "waiting", and credits nothing', (t) async {
    // 2026-10-30: a real KES 1 sandbox payment sat on "pending" after the M-Pesa message arrived
    final backend = FakeBackend(balance: 0)
      ..topUpPendingPolls = 2
      ..topUpOutcome = 'unconfirmed';
    final h = await pumpApp(t, backend, size: const Size(390, 1600)); // tall: every button on screen
    await t.tap(find.text('Wallet').last);
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Top up'));
    await t.pumpAndSettle();
    await t.enterText(find.widgetWithText(TextFormField, 'Amount'), '500');
    await t.tap(find.widgetWithText(FilledButton, 'Continue'));
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Send M-Pesa prompt'));
    await pumpUntilFound(t, find.text('Not confirmed yet'), step: const Duration(milliseconds: 500));
    expect(find.textContaining('If you got an M-Pesa message for it'), findsOneWidget);
    expect(find.textContaining('Waiting for M-Pesa'), findsNothing);
    expect(find.textContaining('nothing was taken'), findsNothing, reason: 'the money may well have been taken');
    expect(backend.balance, 0);
    expect(h.haptics.events, isNot(contains(HapticEvent.confirmed)));
    await tapVisible(t, find.widgetWithText(FilledButton, 'Back to wallet'));
    await t.pumpAndSettle();
    expect(find.text('Not confirmed yet · being checked'), findsOneWidget, reason: 'the history says the same');
    expect(find.text('Pending M-Pesa confirmation'), findsNothing);
    // starting another top-up: the player is told first that the last one may have been paid (ADR 0054)
    await t.tap(find.widgetWithText(FilledButton, 'Top up'));
    await t.pumpAndSettle();
    expect(find.text('Your last top-up is being checked'), findsOneWidget);
    expect(find.textContaining('do not pay again'), findsOneWidget);
    await t.enterText(find.widgetWithText(TextFormField, 'Amount'), '200');
    await tapVisible(t, find.widgetWithText(FilledButton, 'Continue'));
    await t.pumpAndSettle();
    expect(find.textContaining('is still being checked: if M-Pesa took that money, do not pay again'), findsOneWidget);
  });

  testWidgets('for a top-up M-Pesa never confirmed, the receipt from the M-Pesa message gets it credited', (t) async {
    // 2026-10-31: the player has the M-Pesa message; the server asks M-Pesa about the receipt and credits the top-up
    final backend = FakeBackend(balance: 0)
      ..topUpPendingPolls = 2
      ..topUpOutcome = 'unconfirmed';
    await pumpApp(t, backend, size: const Size(390, 1600)); // tall: every button on screen
    await t.tap(find.text('Wallet').last);
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Top up'));
    await t.pumpAndSettle();
    await t.enterText(find.widgetWithText(TextFormField, 'Amount'), '500');
    await t.tap(find.widgetWithText(FilledButton, 'Continue'));
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Send M-Pesa prompt'));
    await pumpUntilFound(t, find.text('Not confirmed yet'), step: const Duration(milliseconds: 500));
    expect(find.text('Got an M-Pesa message for this payment?'), findsOneWidget);
    await t.enterText(find.widgetWithText(TextField, 'M-Pesa receipt'), 'short');
    await tapVisible(t, find.widgetWithText(FilledButton, 'Send receipt'));
    await t.pumpAndSettle();
    expect(find.textContaining('10 letters and digits'), findsWidgets, reason: 'checked before it is sent');
    await t.enterText(find.widgetWithText(TextField, 'M-Pesa receipt'), 'qj7xk2m9pl');
    await tapVisible(t, find.widgetWithText(FilledButton, 'Send receipt'));
    await t.pumpAndSettle();
    expect(find.text('Receipt QJ7XK2M9PL sent'), findsOneWidget, reason: 'upper-cased, acknowledged, not yet credited');
    expect(backend.balance, 0);
    await tapVisible(t, find.text('Check again'));
    await t.pumpAndSettle();
    expect(find.text('Credited'), findsOneWidget, reason: 'M-Pesa confirmed the receipt and the top-up is credited');
    expect(backend.balance, 500);
    await tapVisible(t, find.widgetWithText(FilledButton, 'Back to wallet'));
    await t.pumpAndSettle();
    expect(find.text('KES 500'), findsWidgets);
  });

  testWidgets('a receipt M-Pesa cannot confirm is left with the team, and the player may correct it', (t) async {
    final backend = FakeBackend(balance: 0)
      ..topUpPendingPolls = 1
      ..topUpOutcome = 'unconfirmed'
      ..claimOutcome = 'unverified';
    await pumpApp(t, backend, size: const Size(390, 1600)); // tall: every button on screen
    await t.tap(find.text('Wallet').last);
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Top up'));
    await t.pumpAndSettle();
    await t.enterText(find.widgetWithText(TextFormField, 'Amount'), '500');
    await t.tap(find.widgetWithText(FilledButton, 'Continue'));
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Send M-Pesa prompt'));
    await pumpUntilFound(t, find.text('Not confirmed yet'), step: const Duration(milliseconds: 500));
    await t.enterText(find.widgetWithText(TextField, 'M-Pesa receipt'), 'ZZ00000000');
    await tapVisible(t, find.widgetWithText(FilledButton, 'Send receipt'));
    await t.pumpAndSettle();
    await tapVisible(t, find.text('Check again'));
    await t.pumpAndSettle();
    expect(find.text('Not confirmed by M-Pesa yet'), findsOneWidget);
    expect(find.textContaining('does not exist'), findsOneWidget, reason: "M-Pesa's reason is shown");
    expect(
      find.widgetWithText(TextField, 'M-Pesa receipt'),
      findsOneWidget,
      reason: 'a mistyped code can be corrected',
    );
    expect(backend.balance, 0);
    // the wallet history says the same and opens the same form
    await tapVisible(t, find.widgetWithText(FilledButton, 'Back to wallet'));
    await t.pumpAndSettle();
    expect(find.textContaining('Receipt ZZ00000000 not confirmed yet'), findsOneWidget);
    await t.tap(find.textContaining('Receipt ZZ00000000 not confirmed yet'));
    await t.pumpAndSettle();
    expect(find.text('Got an M-Pesa message for this payment?'), findsOneWidget);
  });

  testWidgets('the top-up minimum and its quick pick come from the server: KES 1 while testing', (t) async {
    final backend = FakeBackend(balance: 0)
      ..topUpMin = 1
      ..topUpPendingPolls = 1;
    await pumpApp(t, backend);
    await t.tap(find.text('Wallet').last);
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Top up'));
    await t.pumpAndSettle();
    expect(find.text('KES 1 to KES 250,000, whole shillings'), findsOneWidget);
    await t.tap(find.widgetWithText(ActionChip, 'KES 1'));
    await t.tap(find.widgetWithText(FilledButton, 'Continue'));
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Send M-Pesa prompt'));
    await pumpUntilFound(t, find.text('Credited'), step: const Duration(milliseconds: 500));
    expect(backend.balance, 1);
  });

  testWidgets('after a top-up the next one waits out the cooldown, and the app says how long', (t) async {
    final backend = FakeBackend(balance: 0)
      ..topUpMin = 1
      ..topUpPendingPolls = 1
      ..topUpCooldownS = 120;
    await pumpApp(t, backend);
    await t.tap(find.text('Wallet').last);
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Top up'));
    await t.pumpAndSettle();
    expect(find.textContaining('You can top up again'), findsNothing, reason: 'no wait before the first prompt');
    await t.tap(find.widgetWithText(ActionChip, 'KES 1'));
    await t.tap(find.widgetWithText(FilledButton, 'Continue'));
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Send M-Pesa prompt'));
    await t.pump();
    await t.pump();
    expect(find.textContaining('You can top up again in 2 minutes'), findsOneWidget);
    await pumpUntilFound(t, find.text('Credited'), step: const Duration(milliseconds: 500));
    await tapVisible(t, find.widgetWithText(FilledButton, 'Back to wallet'));
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Top up'));
    await t.pumpAndSettle();
    expect(find.textContaining(RegExp(r'You can top up again in \d')), findsOneWidget);
    final cont = t.widget<FilledButton>(find.widgetWithText(FilledButton, 'Continue'));
    expect(cont.onPressed, isNull, reason: 'Continue waits out the cooldown');
  });

  testWidgets('below the server minimum the form refuses before sending', (t) async {
    await pumpApp(t, FakeBackend());
    await t.tap(find.text('Wallet').last);
    await t.pumpAndSettle();
    await t.tap(find.widgetWithText(FilledButton, 'Top up'));
    await t.pumpAndSettle();
    expect(find.widgetWithText(ActionChip, 'KES 1'), findsNothing, reason: 'no quick pick below the minimum');
    await t.enterText(find.widgetWithText(TextFormField, 'Amount'), '1');
    await t.tap(find.widgetWithText(FilledButton, 'Continue'));
    await t.pumpAndSettle();
    expect(find.text('Enter KES 10 to KES 250,000.'), findsOneWidget);
  });

  testWidgets('a draw names its winning ticket by number', (t) async {
    await pumpApp(t, FakeBackend());
    await t.tap(find.text('Draws').last);
    await t.pumpAndSettle();
    expect(find.textContaining('Every ticket is one entry'), findsOneWidget);
    expect(find.text('Your draw periods'), findsNothing, reason: 'periods are the shared calendar now');
  });

  testWidgets('phones get a bottom bar', (t) async {
    await pumpApp(t, FakeBackend());
    expect(find.byType(NavigationBar), findsOneWidget);
    expect(find.byType(NavigationRail), findsNothing);
  });

  testWidgets('desktop layout', (t) async {
    await pumpApp(t, FakeBackend(), size: const Size(1440, 900));
    expect(find.byType(NavigationBar), findsNothing);
    expect(t.widget<NavigationRail>(find.byType(NavigationRail)).extended, isTrue);
    await t.tap(find.text('Tickets').last);
    await t.pumpAndSettle();
    expect(t.takeException(), isNull);
    expect(find.widgetWithText(FilledButton, 'Buy a ticket · KES 50'), findsOneWidget);
  });

  testWidgets('tablet layout uses a labelled rail', (t) async {
    await pumpApp(t, FakeBackend(), size: const Size(820, 1180));
    expect(t.widget<NavigationRail>(find.byType(NavigationRail)).extended, isFalse);
  });

  for (final screen in ['Home', 'Tickets', 'Draws', 'Wallet', 'Account']) {
    testWidgets('$screen works at 200% text on a small phone', (t) async {
      await pumpApp(t, FakeBackend(), size: const Size(360, 740), textScale: 2);
      await t.tap(find.text(screen).last);
      await t.pumpAndSettle();
      expect(t.takeException(), isNull, reason: 'no overflow');
    });
  }

  testWidgets('the buy button can be used from the keyboard', (t) async {
    await pumpApp(t, FakeBackend(), size: const Size(1440, 900));
    await t.tap(find.text('Tickets').last);
    await t.pumpAndSettle();
    final button = find.widgetWithText(FilledButton, 'Buy a ticket · KES 50');
    Focus.of(t.element(find.descendant(of: button, matching: find.byType(Text)).first)).requestFocus();
    await t.pump();
    await t.sendKeyEvent(LogicalKeyboardKey.enter);
    await t.pumpAndSettle();
    expect(find.text('Buy a ticket for KES 50?'), findsOneWidget);
  });

  testWidgets('the quantity is read out as it changes', (t) async {
    final s = t.ensureSemantics();
    await pumpApp(t, FakeBackend());
    await goToTickets(t);
    expect(find.bySemanticsLabel('1 ticket'), findsOneWidget);
    await tapVisible(t, find.byTooltip('One more'));
    await t.pumpAndSettle();
    final node = t.getSemantics(find.ancestor(of: find.text('2'), matching: find.byType(Semantics)).first);
    expect(node.label, '2 tickets');
    expect(node.getSemanticsData().flagsCollection.isLiveRegion, isTrue, reason: 'the new count is announced');
    s.dispose();
  });

  testWidgets('with haptics off a purchase gives no vibration but works the same', (t) async {
    final h = await pumpApp(t, FakeBackend(), hapticsOn: false);
    await goToTickets(t);
    await buyOne(t);
    await pumpUntilFound(t, find.text('Ticket bought'));
    expect(h.haptics.events, isEmpty);
    await t.pumpAndSettle();
  });

  testWidgets('when the session ends the player is sent to sign in, with an explanation', (t) async {
    final backend = FakeBackend();
    await pumpApp(t, backend);
    backend.access = 'rotated-elsewhere'; // the token we hold is no longer valid, and refresh will fail
    backend.refreshFails = true;
    await t.tap(find.text('Wallet').last);
    await t.pumpAndSettle();
    expect(find.text('Your session timed out'), findsOneWidget);
    expect(find.textContaining('For your security, sign in again'), findsOneWidget);
  });

  testWidgets('a session that lapsed while the app was closed is explained on opening it', (t) async {
    final backend = FakeBackend()..refreshFails = true;
    await pumpApp(t, backend, signedIn: false, storedRefresh: 'refresh-old');
    expect(find.text('Your session timed out'), findsOneWidget);
  });

  testWidgets('signing out on purpose shows no timeout message', (t) async {
    final h = await pumpApp(t, FakeBackend());
    await h.container.read(sessionManagerProvider).signOut();
    await t.pumpAndSettle();
    expect(find.text('Your session timed out'), findsNothing);
  });

  testWidgets('verification starts from the names and ID number given at sign-up, with no date of birth', (t) async {
    final backend = FakeBackend(kyc: 'none');
    final h = await pumpApp(t, backend);
    h.container.read(routerProvider).go('/account/verify');
    await t.pumpAndSettle();
    expect(find.text('Date of birth'), findsNothing, reason: 'an M-Pesa line is an adult’s: no date of birth is asked');
    final id = t.widget<TextFormField>(find.widgetWithText(TextFormField, 'National ID number'));
    final name = t.widget<TextFormField>(find.widgetWithText(TextFormField, 'Full name'));
    expect(id.controller!.text, '12345678');
    expect(name.controller!.text, 'Jane Wanjiru');
    await tapVisible(t, find.widgetWithText(FilledButton, 'Submit for verification'));
    await t.pumpAndSettle();
    final sent = backend.requests.lastWhere((r) => r.method == 'POST' && r.url.path == '/v1/kyc');
    expect(sent.body, contains('"national_id":"12345678"'));
    expect(sent.body, contains('"full_name":"Jane Wanjiru"'));
    expect(sent.body, isNot(contains('date_of_birth')));
  });

  testWidgets('the withdrawal range comes from the server: a KES 20 minimum shows as a quick pick', (t) async {
    final b = FakeBackend(balance: 5000)..withdrawBounds = {'min_kes': 20, 'max_kes': 70000};
    final h = await pumpApp(t, b);
    h.container.read(routerProvider).go('/wallet/withdraw');
    await t.pumpAndSettle();
    expect(find.text('KES 20'), findsOneWidget);
    expect(find.text('KES 100'), findsOneWidget);
  });

  testWidgets('while the server has no M-Pesa payouts the withdraw screen says so instead of a form', (t) async {
    final b = FakeBackend(balance: 5000)..withdrawBounds = null;
    final h = await pumpApp(t, b);
    h.container.read(routerProvider).go('/wallet/withdraw');
    await t.pumpAndSettle();
    expect(find.text('Withdrawals are not available right now'), findsOneWidget);
    expect(find.text('Continue'), findsNothing);
  });

  testWidgets('a strip says when the server cannot be reached, and Retry clears it once it can', (t) async {
    final b = FakeBackend(balance: 1250);
    final h = await pumpApp(t, b);
    expect(find.text("Can't reach the server. What you see may be out of date."), findsNothing);
    b.offline = true;
    h.container.invalidate(walletStatementProvider);
    await t.pumpAndSettle();
    expect(find.text("Can't reach the server. What you see may be out of date."), findsOneWidget);
    b.offline = false;
    await t.tap(find.text('Retry'));
    await t.pumpAndSettle();
    expect(find.text("Can't reach the server. What you see may be out of date."), findsNothing);
    expect(find.text('KES 1,250'), findsWidgets);
  });
}
