import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../app/providers.dart';
import '../data/complaints_repository.dart';
import '../domain/complaint_models.dart';

final complaintsRepositoryProvider = Provider<ComplaintsRepository>(
  (ref) => ComplaintsRepository(ref.watch(apiClientProvider)),
);

/// The player's complaints, newest first.
final myComplaintsProvider = FutureProvider<List<Complaint>>((ref) => ref.watch(complaintsRepositoryProvider).mine());

/// One complaint with what was said on it.
final complaintProvider = FutureProvider.family<Complaint, String>(
  (ref, id) => ref.watch(complaintsRepositoryProvider).get(id),
);
