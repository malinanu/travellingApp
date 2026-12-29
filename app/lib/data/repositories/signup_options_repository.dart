// Sign-up options (travel styles and interests) from GET /signup-options,
// managed by admins in the admin panel. Starts from the last good response
// on this device, else the bundled list, then refreshes with a conditional
// GET on launch and on resume once the copy is older than
// kSignupOptionsFreshFor. A failed fetch keeps whatever is showing.

import 'dart:async';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart' show AppLifecycleListener;
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/storage/local_store.dart';
import '../catalog/signup_options.dart';
import 'repositories.dart';
import 'package:spotto/core/api/api_error.dart';

const kSignupOptionsFreshFor = Duration(minutes: 30);

class SignupOptionsNotifier extends Notifier<SignupOptions> {
  AppLifecycleListener? _lifecycleListener;

  @override
  SignupOptions build() {
    ref.onDispose(() => _lifecycleListener?.dispose());
    _lifecycleListener = AppLifecycleListener(onResume: _refreshIfStale);
    Future.microtask(_refreshIfStale);
    final cached = SignupOptions.tryParse(ref.read(localStoreProvider).getJson(StoreKeys.signupOptions));
    return cached ?? SignupOptions.bundled;
  }

  Future<void> _refreshIfStale() async {
    final at = int.tryParse(ref.read(localStoreProvider).getString(StoreKeys.signupOptionsAt) ?? '');
    if (freshFor(at, kSignupOptionsFreshFor) != null) return;
    await refresh();
  }

  Future<void> refresh() async {
    try {
      final store = ref.read(localStoreProvider);
      // Only send the ETag when the cached body it belongs to is still there.
      final hasCache = store.getJson(StoreKeys.signupOptions) != null;
      final etag = hasCache ? store.getString(StoreKeys.signupOptionsEtag) : null;
      final res = await ref
          .read(apiProvider)
          .dio
          .get(
            '/signup-options',
            options: Options(
              headers: etag != null ? {'If-None-Match': etag} : null,
              validateStatus: (s) => s != null && ((s >= 200 && s < 300) || s == 304),
            ),
          );
      final now = '${DateTime.now().millisecondsSinceEpoch}';
      if (res.statusCode == 304) {
        await store.setString(StoreKeys.signupOptionsAt, now);
        return;
      }
      final parsed = SignupOptions.tryParse(res.data);
      if (parsed == null) return;
      if (!ref.mounted) return;
      state = parsed;
      await store.setJson(StoreKeys.signupOptions, (res.data as Map).cast<String, dynamic>());
      await store.setString(StoreKeys.signupOptionsAt, now);
      final newEtag = res.headers.value('etag');
      if (newEtag != null && newEtag.isNotEmpty) {
        await store.setString(StoreKeys.signupOptionsEtag, newEtag);
      }
    } catch (e) {
      logFailure('signupOptionsProvider refresh', e);
    }
  }
}

final signupOptionsProvider = NotifierProvider<SignupOptionsNotifier, SignupOptions>(SignupOptionsNotifier.new);
