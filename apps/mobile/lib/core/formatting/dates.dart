// Times are shown in Nairobi time, the zone the play day, draws and limits run on, whatever zone the device is set to.
// The offset comes from the IANA time zone database (Africa/Nairobi), never from the device or a fixed number.

import 'package:timezone/data/latest_10y.dart' as tzdata;
import 'package:timezone/timezone.dart' as tz;

/// Africa/Nairobi, loaded once on first use (a top-level final is initialised lazily).
final tz.Location nairobi = () {
  tzdata.initializeTimeZones();
  return tz.getLocation('Africa/Nairobi');
}();

const _months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const _days = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];

/// The instant on Nairobi's wall clock.
tz.TZDateTime _eat(DateTime instant) => tz.TZDateTime.from(instant, nairobi);

String _two(int n) => n.toString().padLeft(2, '0');

/// "27 Oct 2026, 00:30 EAT".
String formatEat(DateTime instant) {
  final t = _eat(instant);
  return '${t.day} ${_months[t.month - 1]} ${t.year}, ${_two(t.hour)}:${_two(t.minute)} EAT';
}

/// "00:30" (Nairobi time).
String formatEatTime(DateTime instant) {
  final t = _eat(instant);
  return '${_two(t.hour)}:${_two(t.minute)}';
}

/// A calendar date such as a play day: "Mon 26 Oct".
String formatDay(DateTime date) => '${_days[date.weekday - 1]} ${date.day} ${_months[date.month - 1]}';

/// A draw period: "Mon 26 Oct 2026", "1 – 31 Oct 2026", "28 Sep – 4 Oct 2026", "1 Oct – 31 Dec 2026".
String formatPeriod(DateTime start, DateTime end) {
  if (start == end) return '${formatDay(start)} ${start.year}';
  final endText = '${end.day} ${_months[end.month - 1]} ${end.year}';
  if (start.year == end.year && start.month == end.month) return '${start.day} – $endText';
  final startText = start.year == end.year
      ? '${start.day} ${_months[start.month - 1]}'
      : '${start.day} ${_months[start.month - 1]} ${start.year}';
  return '$startText – $endText';
}

const _monthsLong = [
  'January',
  'February',
  'March',
  'April',
  'May',
  'June',
  'July',
  'August',
  'September',
  'October',
  'November',
  'December',
];
const _daysLong = ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday'];

/// The Nairobi calendar date of an instant, in full: "Wednesday, 16 December 2026". The weekday is the Nairobi day's.
String formatEatLongDate(DateTime instant) {
  final t = _eat(instant);
  return '${_daysLong[t.weekday - 1]}, ${t.day} ${_monthsLong[t.month - 1]} ${t.year}';
}

/// The Nairobi time of an instant on a 12-hour clock: "3:34 PM EAT", "12:05 AM EAT".
String formatEatClock(DateTime instant) {
  final t = _eat(instant);
  final h = t.hour % 12 == 0 ? 12 : t.hour % 12;
  return '$h:${_two(t.minute)} ${t.hour < 12 ? 'AM' : 'PM'} EAT';
}

/// Short, for lists: "Wed 16 Dec 2026 · 3:34 PM EAT".
String formatEatStamp(DateTime instant) {
  final t = _eat(instant);
  return '${_days[t.weekday - 1]} ${t.day} ${_months[t.month - 1]} ${t.year} · ${formatEatClock(instant)}';
}

/// Short, with the Nairobi weekday: "Tue 27 Oct, 00:00".
String formatEatDayTime(DateTime instant) {
  final t = _eat(instant);
  return '${_days[t.weekday - 1]} ${t.day} ${_months[t.month - 1]}, ${_two(t.hour)}:${_two(t.minute)}';
}
