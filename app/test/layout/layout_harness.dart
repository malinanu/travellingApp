// Renders whole app screens at phone and tablet sizes, so a layout that
// overflows, clips or crashes on an iPad or Android tablet fails CI before
// anyone installs the build. See tablet_layout_test.dart.
//
// The screens run against the real router, theme and providers. API calls
// are answered from fixtures.json (recorded from a local API seeded with the
// demo data), so the screens show real-looking content and no request leaves
// the test.

import 'dart:convert';
import 'dart:io';
import 'dart:ui' as ui;

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:google_maps_flutter_platform_interface/google_maps_flutter_platform_interface.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/app/router.dart';
import 'package:spotto/core/api/api_client.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/core/theme/theme.dart';
import 'package:spotto/data/repositories/repositories.dart';

/// A device size to render at. Sizes are logical pixels, as Flutter lays out.
class LayoutSize {
  final String name;
  final Size size;
  const LayoutSize(this.name, this.size);
  bool get isTablet => size.shortestSide >= 600;
  @override
  String toString() => '$name ${size.width.toInt()}x${size.height.toInt()}';
}

const layoutSizes = <LayoutSize>[
  LayoutSize('iphone-se', Size(375, 667)),
  LayoutSize('iphone-pro-max', Size(430, 932)),
  LayoutSize('phone-landscape', Size(844, 390)),
  LayoutSize('android-tablet-7in', Size(600, 960)),
  LayoutSize('ipad-portrait', Size(768, 1024)),
  LayoutSize('ipad-landscape', Size(1024, 768)),
  LayoutSize('ipad-pro-portrait', Size(1024, 1366)),
  LayoutSize('ipad-pro-landscape', Size(1366, 1024)),
];

final _fontsLoaded = <String>{};

/// Loads the app's real fonts (Fredoka, Nunito) and the Material icons, so
/// text in the tests is as wide as on a phone. The test font draws every
/// glyph as a square, which overflows where the real fonts would not.
Future<void> loadLayoutFonts() async {
  final dir = '${Directory.current.path}/test/layout/fonts';
  Future<void> load(String family, List<String> files) async {
    if (_fontsLoaded.contains(family)) return;
    final loader = FontLoader(family);
    for (final f in files) {
      final file = File(f);
      if (!file.existsSync()) continue;
      loader.addFont(Future.value(ByteData.view(Uint8List.fromList(file.readAsBytesSync()).buffer)));
    }
    await loader.load();
    _fontsLoaded.add(family);
  }

  await load('Fredoka', ['$dir/Fredoka.ttf']);
  await load('Nunito', ['$dir/Nunito.ttf']);
  final flutterRoot = Platform.environment['FLUTTER_ROOT'];
  if (flutterRoot != null) {
    final material = '$flutterRoot/bin/cache/artifacts/material_fonts';
    await load('MaterialIcons', ['$material/MaterialIcons-Regular.otf']);
    await load('Roboto', ['$material/Roboto-Regular.ttf', '$material/Roboto-Medium.ttf', '$material/Roboto-Bold.ttf']);
  }
}

/// Every request path the screens made that has no fixture, so a new
/// endpoint shows up in the test output instead of failing silently.
final missingFixtures = <String>{};

Map<String, dynamic>? _fixtures;

Map<String, dynamic> _loadFixtures() {
  final file = File('${Directory.current.path}/test/layout/fixtures.json');
  return _fixtures ??= file.existsSync() ? jsonDecode(file.readAsStringSync()) as Map<String, dynamic> : {};
}

/// Answers each request from fixtures.json by path; anything else gets the
/// same error the app sees offline, so screens show their offline state.
class FixtureInterceptor extends Interceptor {
  @override
  void onRequest(RequestOptions options, RequestInterceptorHandler handler) {
    final fixtures = _loadFixtures();
    final path = options.uri.path;
    final key = '${options.method} $path';
    if (fixtures.containsKey(key)) {
      handler.resolve(Response(requestOptions: options, statusCode: 200, data: fixtures[key]));
      return;
    }
    missingFixtures.add(key);
    handler.reject(
      DioException(requestOptions: options, type: DioExceptionType.connectionError, message: 'no fixture for $key'),
    );
  }
}

const _signedInUser = {
  'id': 'usr_lena',
  'email': 'lena@spotto.dev',
  'name': 'Lena',
  'role': 'traveller',
  'country': 'Germany',
  'shareLocation': false,
};

/// Mocks the plugins a signed-in start touches, so they answer like a
/// device that has said no to everything (no location, no notifications).
void mockPlatformChannels() {
  final messenger = TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
  messenger.setMockMethodCallHandler(
    const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
    (call) async => call.method == 'read' && call.arguments['key'] == StoreKeys.token ? 'layout-test-token' : null,
  );
  messenger.setMockMethodCallHandler(const MethodChannel('flutter.baseflow.com/geolocator'), (call) async {
    switch (call.method) {
      case 'checkPermission':
      case 'requestPermission':
        return 1; // denied
      case 'isLocationServiceEnabled':
        return false;
    }
    return null;
  });
}

/// Draws a flat stand-in where a Google map goes: the map itself is a
/// native view, which widget tests can't create.
class _FakeMapsPlatform extends GoogleMapsFlutterPlatform {
  @override
  Widget buildViewWithConfiguration(
    int creationId,
    PlatformViewCreatedCallback onPlatformViewCreated, {
    required MapWidgetConfiguration widgetConfiguration,
    MapConfiguration mapConfiguration = const MapConfiguration(),
    MapObjects mapObjects = const MapObjects(),
  }) => const ColoredBox(color: Color(0xFFDCE8E4), child: SizedBox.expand());
}

/// Builds the signed-in app with onboarding done, at [route]. [answer], when
/// given, sees every request first: a test answers the calls its flow makes
/// and leaves the rest to the fixtures.
Future<ProviderContainer> pumpSpottoAt(
  WidgetTester tester,
  LayoutSize size,
  String route, {
  Interceptor? answer,
}) async {
  SharedPreferences.setMockInitialValues({
    StoreKeys.installed: true,
    StoreKeys.me: jsonEncode(_signedInUser),
    StoreKeys.prefs: jsonEncode({
      'styles': ['Foodie', 'Explorer'],
      'interests': ['Food', 'Beaches', 'Culture'],
    }),
    StoreKeys.hasSelectedLanguage: true,
    StoreKeys.appLanguage: 'en',
  });
  mockPlatformChannels();
  GoogleMapsFlutterPlatform.instance = _FakeMapsPlatform();
  final store = await LocalStore.init();
  final api = ApiClient(store);
  api.dio.interceptors.insert(0, FixtureInterceptor());
  if (answer != null) api.dio.interceptors.insert(0, answer);

  tester.view.physicalSize = size.size * 2;
  tester.view.devicePixelRatio = 2;
  tester.view.padding = size.isTablet
      ? const FakeViewPadding(top: 48, bottom: 40)
      : (size.size.width > size.size.height
            ? const FakeViewPadding(left: 94, right: 94, bottom: 42)
            : const FakeViewPadding(top: 94, bottom: 68));
  addTearDown(tester.view.reset);

  final container = ProviderContainer(
    retry: (_, _) => null,
    overrides: [localStoreProvider.overrideWithValue(store), apiProvider.overrideWithValue(api)],
  );
  addTearDown(container.dispose);
  final router = container.read(routerProvider);
  router.go(route);
  final base = spottoTheme();
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp.router(
        debugShowCheckedModeBanner: false,
        theme: base.copyWith(textTheme: _withFallback(base.textTheme)),
        routerConfig: router,
      ),
    ),
  );
  for (var i = 0; i < 12; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
  return container;
}

// google_fonts can't download in tests, so point each style's fallback at
// the fonts loadLayoutFonts registered under their plain family names.
TextTheme _withFallback(TextTheme t) {
  TextStyle? fix(TextStyle? s) {
    if (s == null) return null;
    final fam = (s.fontFamily ?? '').split('_').first;
    return s.copyWith(fontFamily: fam.isEmpty ? 'Nunito' : fam, fontFamilyFallback: const ['Nunito', 'Roboto']);
  }

  return t.copyWith(
    displayLarge: fix(t.displayLarge),
    displayMedium: fix(t.displayMedium),
    displaySmall: fix(t.displaySmall),
    headlineLarge: fix(t.headlineLarge),
    headlineMedium: fix(t.headlineMedium),
    headlineSmall: fix(t.headlineSmall),
    titleLarge: fix(t.titleLarge),
    titleMedium: fix(t.titleMedium),
    titleSmall: fix(t.titleSmall),
    bodyLarge: fix(t.bodyLarge),
    bodyMedium: fix(t.bodyMedium),
    bodySmall: fix(t.bodySmall),
    labelLarge: fix(t.labelLarge),
    labelMedium: fix(t.labelMedium),
    labelSmall: fix(t.labelSmall),
  );
}

/// When LAYOUT_SHOTS names a folder, writes a PNG of the screen there.
Future<void> maybeSaveShot(WidgetTester tester, String name) async {
  final dir = Platform.environment['LAYOUT_SHOTS'];
  if (dir == null || dir.isEmpty) return;
  final boundary = tester.renderObject<RenderRepaintBoundary>(find.byType(RepaintBoundary).first);
  final error = await tester.runAsync(() async {
    final ui.Image image = await boundary.toImage(pixelRatio: 1);
    final bytes = await image.toByteData(format: ui.ImageByteFormat.png);
    Directory(dir).createSync(recursive: true);
    File('$dir/$name.png').writeAsBytesSync(bytes!.buffer.asUint8List());
    return null;
  });
  if (error != null) debugPrint('screenshot $name failed: $error');
}

/// Collects layout errors (overflow, unbounded sizes) raised while [body]
/// runs, instead of letting the first one stop the test.
Future<List<String>> collectLayoutErrors(Future<void> Function() body) async {
  final errors = <String>[];
  final previous = FlutterError.onError;
  FlutterError.onError = (details) {
    // Pictures load from the network, which tests don't have.
    if (details.library == 'image resource service') return;
    final text = details.exceptionAsString();
    final where = details.context?.toDescription() ?? '';
    final info = details.informationCollector?.call().map((e) => e.toDescription()).join(' ') ?? '';
    final widget = RegExp(r'The relevant error-causing widget was:?\s*(\S+)').firstMatch(info)?.group(1) ?? '';
    errors.add('${text.split('\n').first} $where $widget'.trim());
    // LAYOUT_DEBUG=1 prints the whole report, with the widget that overflowed.
    if (Platform.environment['LAYOUT_DEBUG'] != null) debugPrint(details.toString());
  };
  try {
    await body();
  } finally {
    FlutterError.onError = previous;
  }
  return errors;
}

@visibleForTesting
void debugPrintMissingFixtures() {
  if (missingFixtures.isNotEmpty) debugPrint('no fixture for: ${missingFixtures.toList()..sort()}');
}
