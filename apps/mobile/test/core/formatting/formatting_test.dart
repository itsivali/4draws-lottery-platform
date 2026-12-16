import 'package:flutter_test/flutter_test.dart';
import 'package:lottery_mobile/core/formatting/dates.dart';
import 'package:lottery_mobile/core/formatting/money.dart';
import 'package:lottery_mobile/core/formatting/phone.dart';

void main() {
  test('KES amounts are whole shillings with thousands separators', () {
    expect(formatKes(0), 'KES 0');
    expect(formatKes(100), 'KES 100');
    expect(formatKes(1250), 'KES 1,250');
    expect(formatKes(150000), 'KES 150,000');
    expect(formatKes(1234567), 'KES 1,234,567');
    expect(formatKes(-100), '−KES 100');
  });

  test('signed amounts show the direction of a wallet movement', () {
    expect(formatKes(950, signed: true), '+KES 950');
    expect(formatKes(-100, signed: true), '−KES 100');
  });

  test('Nairobi time comes from the time zone database: Africa/Nairobi, EAT, three hours ahead all year', () {
    expect(nairobi.name, 'Africa/Nairobi');
    for (final instant in [
      DateTime.utc(2026, 1, 15, 12),
      DateTime.utc(2026, 7, 15, 12),
      DateTime.utc(2030, 3, 31, 1),
    ]) {
      final z = nairobi.timeZone(instant.millisecondsSinceEpoch);
      expect(z.abbreviation, 'EAT', reason: '$instant');
      expect(z.offset, const Duration(hours: 3), reason: '$instant');
      expect(z.isDst, isFalse, reason: '$instant');
    }
    // a local DateTime (whatever zone the device is in) is shown by its instant, not its wall clock
    final local = DateTime.utc(2026, 12, 16, 16, 48).toLocal();
    expect(formatEatClock(local), '7:48 PM EAT');
  });

  test('times are shown in Nairobi time (EAT, UTC+3, no daylight saving), whatever the device zone', () {
    final t = DateTime.utc(2026, 10, 26, 21, 30);
    expect(formatEat(t), '27 Oct 2026, 00:30 EAT');
    expect(formatEatTime(t), '00:30');
    expect(formatEat(DateTime.parse('2026-10-26T10:05:00+03:00')), '26 Oct 2026, 10:05 EAT');
  });

  test('a purchase time in full, Nairobi day and 12-hour clock: the weekday is the Nairobi date\'s', () {
    final t = DateTime.utc(2026, 12, 16, 12, 34, 56);
    expect(formatEatLongDate(t), 'Wednesday, 16 December 2026');
    expect(formatEatClock(t), '3:34 PM EAT');
    expect(formatEatStamp(t), 'Wed 16 Dec 2026 · 3:34 PM EAT');
    // 21:05 UTC on the 16th is 00:05 on Thursday the 17th in Nairobi
    final late = DateTime.utc(2026, 12, 16, 21, 5);
    expect(formatEatLongDate(late), 'Thursday, 17 December 2026');
    expect(formatEatClock(late), '12:05 AM EAT');
    expect(formatEatClock(DateTime.parse('2026-12-16T12:00:00+03:00')), '12:00 PM EAT');
    expect(formatEatLongDate(DateTime.parse('2026-12-31T23:59:59+03:00')), 'Thursday, 31 December 2026');
    expect(formatEatLongDate(DateTime.utc(2026, 12, 31, 21)), 'Friday, 1 January 2027');
    expect(formatEatLongDate(DateTime.utc(2028, 2, 29, 6)), 'Tuesday, 29 February 2028');
    // the same instant given in another zone reads the same
    expect(formatEatClock(DateTime.parse('2026-12-16T04:34:00-08:00')), '3:34 PM EAT');
  });

  test('calendar dates (play days, draw periods) are not shifted by time zones', () {
    expect(formatDay(DateTime.utc(2026, 10, 26)), 'Mon 26 Oct');
    expect(formatPeriod(DateTime.utc(2026, 10, 1), DateTime.utc(2026, 10, 31)), '1 – 31 Oct 2026');
    expect(formatPeriod(DateTime.utc(2026, 10, 26), DateTime.utc(2026, 10, 26)), 'Mon 26 Oct 2026');
    expect(formatPeriod(DateTime.utc(2026, 9, 28), DateTime.utc(2026, 10, 4)), '28 Sep – 4 Oct 2026');
    expect(formatPeriod(DateTime.utc(2026, 10, 1), DateTime.utc(2026, 12, 31)), '1 Oct – 31 Dec 2026');
  });

  test('phone numbers are shown the way Kenyans write them', () {
    expect(formatMsisdn('254712345678'), '0712 345 678');
    expect(formatMsisdn('254112345678'), '0112 345 678');
    expect(formatMsisdn('weird'), 'weird');
  });

  test('phone input is normalised the way the API accepts it', () {
    expect(isLikelyKenyanMobile('0712345678'), isTrue);
    expect(isLikelyKenyanMobile('+254 712 345 678'), isTrue);
    expect(isLikelyKenyanMobile('254112345678'), isTrue);
    expect(isLikelyKenyanMobile('0612345678'), isFalse);
    expect(isLikelyKenyanMobile('12345'), isFalse);
  });
}
