// Validate-before-submit: missing required fields glow red with a message,
// nothing is sent, and each glow clears as soon as its field is fixed.

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/core/utils/required_fields.dart';
import 'package:spotto/core/widgets/field_glow.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/auth/auth_screen.dart';

void main() {
  group('Rules', () {
    test('email', () {
      expect(Rules.email(''), 'Enter your email');
      expect(Rules.email('nope'), 'Check the email address');
      expect(Rules.email(' a@b.co '), isNull);
    });
    test('password', () {
      expect(Rules.password(''), 'Enter a password');
      expect(Rules.password('short'), 'Use at least 10 characters');
      expect(Rules.password('long-enough-pw'), isNull);
    });
    test('code6', () {
      expect(Rules.code6(''), 'Enter the 6-digit code');
      expect(Rules.code6('12345'), 'The code is 6 digits');
      expect(Rules.code6('123 456'), isNull);
    });
  });

  testWidgets('FieldGlow shows its message only when in error', (tester) async {
    Widget glow(bool error) => MaterialApp(
          home: Scaffold(body: FieldGlow(error: error, message: 'Enter your name', child: const SizedBox(height: 20))),
        );
    await tester.pumpWidget(glow(false));
    expect(find.text('Enter your name'), findsNothing);
    await tester.pumpWidget(glow(true));
    expect(find.text('Enter your name'), findsOneWidget);
  });

  group('AuthScreen register', () {
    setUp(() {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
        const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
        (call) async => null,
      );
    });

    testWidgets('empty submit flags every required field; typing clears only that one', (tester) async {
      tester.view.physicalSize = const Size(900, 2400);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);
      SharedPreferences.setMockInitialValues({});
      final store = await LocalStore.init();
      await tester.pumpWidget(
        ProviderScope(
          overrides: [localStoreProvider.overrideWithValue(store)],
          child: const MaterialApp(home: AuthScreen()),
        ),
      );
      await tester.pump();

      await tester.tap(find.text('New here? Create an account'));
      await tester.pumpAndSettle();

      // Create account is tappable even with nothing filled in.
      final submit = find.widgetWithText(FilledButton, 'Create Account');
      expect(tester.widget<FilledButton>(submit).onPressed, isNotNull);
      await tester.tap(submit);
      await tester.pumpAndSettle();

      expect(find.text('Enter your name'), findsOneWidget);
      expect(find.text('Enter your email'), findsOneWidget);
      expect(find.text('Enter a password'), findsOneWidget);
      expect(find.text('Open the Terms of Use and Privacy Policy and scroll to the end'), findsOneWidget);
      // Nothing was sent, so no spinner.
      expect(find.byType(CircularProgressIndicator), findsNothing);

      await tester.enterText(find.byType(TextField).first, 'Lena');
      await tester.pumpAndSettle();
      expect(find.text('Enter your name'), findsNothing);
      expect(find.text('Enter your email'), findsOneWidget);
    });
  });
}
