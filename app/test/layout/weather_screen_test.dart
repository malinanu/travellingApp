// The weather screen with a real-looking forecast: big "now" header, hourly
// card with rain chances, and the detail tiles, at every phone and tablet
// size, with no overflow. Pictures: LAYOUT_SHOTS=build/weather flutter test test/layout/weather_screen_test.dart

import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/features/traveller/weather/weather_widgets.dart';

import 'layout_harness.dart';

Map<String, dynamic> _snapshot() {
  final now = DateTime.now().toUtc();
  final start = DateTime.utc(now.year, now.month, now.day, now.hour);
  return {
    'now': {
      'temp': 29.4,
      'feelsLike': 34.1,
      'humidity': 78,
      'windSpeed': 14,
      'windDirection': 225,
      'uvIndex': 8,
      'visibility': 10,
      'pressure': 1009,
      'precipProbability': 40,
      'cloudCover': 45,
      'condition': 'cloudy',
      'conditionLabel': 'Partly cloudy',
      'icon': 'CloudSun',
    },
    'hourly': [
      for (var i = 0; i < 24; i++)
        {
          'time': start.add(Duration(hours: i)).toIso8601String(),
          'temp': 29 - (i - 4).abs() * 0.6 + (i > 12 ? -2 : 0),
          'condition': i > 6 && i < 10 ? 'rainy' : 'sunny',
          'conditionLabel': 'x',
          'icon': i > 6 && i < 10 ? 'CloudRain' : 'CloudSun',
          'precipProbability': i > 5 && i < 11 ? 70 : 0,
          'precipMm': 0,
          'windSpeed': 12,
          'uvIndex': 6,
          'cloudCover': 40,
        },
    ],
    'high': 31,
    'low': 24,
    'sunrise': now.subtract(const Duration(hours: 5)).toIso8601String(),
    'sunset': now.add(const Duration(hours: 6)).toIso8601String(),
    'fetchedAt': now.toIso8601String(),
  };
}

class _WeatherAnswer extends Interceptor {
  @override
  void onRequest(RequestOptions options, RequestInterceptorHandler handler) {
    if (options.path.endsWith('/weather/batch')) {
      handler.resolve(Response(requestOptions: options, statusCode: 200, data: {
        'results': {'current': _snapshot()},
      }));
      return;
    }
    handler.next(options);
  }
}

void main() {
  setUpAll(loadLayoutFonts);

  for (final size in layoutSizes) {
    testWidgets('weather with a forecast at $size', (tester) async {
      final errors = await collectLayoutErrors(() async {
        await pumpSpottoAt(tester, size, '/t/weather', answer: _WeatherAnswer());
      });
      await maybeSaveShot(tester, 'weather__${size.name}');
      expect(tester.takeException(), isNull);
      expect(errors, isEmpty, reason: 'weather at $size');
      expect(find.byKey(const Key('weather-now-temp')), findsOneWidget);
      expect(find.text('29°'), findsWidgets);
      expect(find.text('Feels like 34°'), findsOneWidget);

      // The hourly card and the detail tiles sit further down the page.
      final page = find.byWidgetPredicate((w) => w is Scrollable && w.axisDirection == AxisDirection.down).first;
      await tester.scrollUntilVisible(find.byKey(const Key('weather-hourly')), 200, scrollable: page);
      expect(find.text('70%'), findsWidgets);
      await tester.scrollUntilVisible(find.byKey(const Key('weather-tile-wind')), 300, scrollable: page);
      await tester.pump(const Duration(milliseconds: 600));
      expect(find.text('From the southwest'), findsOneWidget);
      await maybeSaveShot(tester, 'weather__${size.name}__details');
      await tester.pumpWidget(const SizedBox.shrink());
      await tester.pump(const Duration(seconds: 1));
    });
  }

  test('labels say what the numbers mean', () {
    expect(uvLabel(1), 'Low');
    expect(uvLabel(8), startsWith('Very high'));
    expect(humidityLabel(85), startsWith('Very humid'));
    expect(compassPoint(0), 'north');
    expect(compassPoint(225), 'southwest');
    expect(compassPoint(350), 'north');
    final rise = DateTime(2027, 1, 2, 6), set = DateTime(2027, 1, 2, 18);
    expect(sunProgress(rise, set, DateTime(2027, 1, 2, 12)), closeTo(0.5, 0.001));
    expect(sunProgress(rise, set, DateTime(2027, 1, 2, 3)), 0);
    expect(sunProgress(rise, set, DateTime(2027, 1, 2, 21)), 1);
  });
}
