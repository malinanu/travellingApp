import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/api/push_notification_service.dart';
import 'package:spotto/core/api/push_settings.dart';

void main() {
  test('push settings fill missing switches with the defaults', () {
    expect(parsePushSettings({'news': true, 'bookings': false}), {
      'bookings': false,
      'flashSales': true,
      'inspirationReady': true,
      'news': true,
    });
    expect(parsePushSettings(<String, dynamic>{}), {
      'bookings': true,
      'flashSales': true,
      'inspirationReady': true,
      'news': false,
    });
    expect(parsePushSettings('not a map'), isNull);
    expect(parsePushSettings(null), isNull);
  });

  test('token platform names match what the API stores', () {
    expect(pushPlatformName(TargetPlatform.iOS), 'ios');
    expect(pushPlatformName(TargetPlatform.android), 'android');
  });
}
