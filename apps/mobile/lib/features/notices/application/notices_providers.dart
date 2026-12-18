import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../app/providers.dart';
import '../data/notices_repository.dart';
import '../domain/notice_models.dart';

final noticesRepositoryProvider = Provider<NoticesRepository>((ref) => NoticesRepository(ref.watch(apiClientProvider)));

/// The player's latest notices, newest first, with the unread count.
final noticesProvider = FutureProvider<NoticePage>((ref) => ref.watch(noticesRepositoryProvider).page());

/// How many notices are unread, for the bell; 0 when they cannot be read (the bell then shows no count).
final unreadNoticesProvider = FutureProvider<int>((ref) async {
  try {
    return (await ref.watch(noticesRepositoryProvider).page(limit: 1)).unread;
  } on Object {
    return 0;
  }
});

/// Which kinds of notice the player gets.
final noticePreferencesProvider = FutureProvider<Map<String, bool>>(
  (ref) => ref.watch(noticesRepositoryProvider).preferences(),
);
