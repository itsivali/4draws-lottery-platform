import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'app_harness.dart';
import 'fake_backend.dart';

/// The main journey, shared by the VM widget test (test/app/journey_test.dart) and the on-device integration test
/// (integration_test/ticket_journey_test.dart): sign in, buy a ticket, a lost answer settled after leaving and coming
/// back, and a top-up that stays pending until confirmed.
/// Scrolls [f] into view, then taps it.
Future<void> tapVisible(WidgetTester t, Finder f) async {
  await t.ensureVisible(f);
  await t.pumpAndSettle();
  await t.tap(f);
}

Future<void> ticketJourney(WidgetTester t, {Size? size}) async {
  final backend = FakeBackend(balance: 300);
  await pumpApp(t, backend, signedIn: false, size: size ?? const Size(390, 844));

  await t.enterText(find.widgetWithText(TextFormField, 'M-Pesa phone number'), '0712345678');
  await t.enterText(find.widgetWithText(TextFormField, 'Password'), 'correct horse battery');
  await t.tap(find.widgetWithText(FilledButton, 'Sign in'));
  await t.pumpAndSettle();

  await t.tap(find.text('Tickets').last);
  await t.pumpAndSettle();
  await tapVisible(t, find.widgetWithText(FilledButton, 'Buy a ticket · KES 50'));
  await t.pumpAndSettle();
  await t.tap(find.widgetWithText(FilledButton, 'Buy for KES 50'));
  await pumpUntilFound(t, find.text('Your ticket is in the draws'));
  await tapVisible(t, find.text('Done'));
  await t.pumpAndSettle();

  // the answer to the second purchase is lost after the server committed it
  backend.loseNextPurchaseAnswer = true;
  await tapVisible(t, find.widgetWithText(FilledButton, 'Buy a ticket · KES 50'));
  await t.pumpAndSettle();
  await t.tap(find.widgetWithText(FilledButton, 'Buy for KES 50'));
  await pumpUntilFound(t, find.text("We're checking whether your purchase went through"));
  // leave and come back while it is being checked
  await t.tap(find.text('Home').last);
  await t.pump(const Duration(seconds: 2));
  await t.tap(find.text('Tickets').last);
  await pumpUntilFound(t, find.text('Your ticket is in the draws'));
  expect(backend.tickets, hasLength(2));
  expect(backend.balance, 200);

  await t.tap(find.text('Wallet').last);
  await t.pumpAndSettle();
  await t.tap(find.widgetWithText(FilledButton, 'Top up'));
  await t.pumpAndSettle();
  await t.enterText(find.widgetWithText(TextFormField, 'Amount'), '200');
  await t.tap(find.widgetWithText(FilledButton, 'Continue'));
  await t.pumpAndSettle();
  await t.tap(find.widgetWithText(FilledButton, 'Send M-Pesa prompt'));
  await pumpUntilFound(t, find.textContaining('Approve the M-Pesa prompt on your phone.'));
  expect(backend.balance, 200);
  await pumpUntilFound(t, find.text('Credited'), step: const Duration(milliseconds: 500));
}

/// Fills in what a new account gives about itself: first name, second name, national ID number (owner, 2026-10-30),
/// and at sign-up the date of birth (ADR 0029).
Future<void> fillIdentity(
  WidgetTester t, {
  String first = 'Jane',
  String second = 'Wanjiru',
  String id = '12345678',
  String dateOfBirth = '17/05/1990',
}) async {
  for (final (label, value) in [
    ('First name', first),
    ('Second name', second),
    ('National ID number', id),
    ('Date of birth', dateOfBirth),
  ]) {
    final f = find.widgetWithText(TextFormField, label);
    if (f.evaluate().isEmpty) continue; // the date of birth is asked at sign-up only
    await t.ensureVisible(f);
    await t.enterText(f, value);
  }
  await t.pump();
}
