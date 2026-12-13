import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

/// The player apps never point anyone at the staff back office (owner, 2026-12-13): no link, no address, no build
/// setting for one, so none of it reaches the web app's JavaScript or the store builds.
void main() {
  test('no player app code names the back office', () {
    final hits = <String>[];
    for (final f in Directory(
      'lib',
    ).listSync(recursive: true).whereType<File>().where((f) => f.path.endsWith('.dart'))) {
      final src = f.readAsStringSync();
      for (final needle in ['BACKOFFICE_URL', 'backoffice.', 'Open the back office', 'backOfficeUrl']) {
        if (src.contains(needle)) hits.add('${f.path}: $needle');
      }
    }
    expect(hits, isEmpty);
  });
}
