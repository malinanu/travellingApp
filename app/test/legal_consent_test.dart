// Sign-up consent: the Terms and Privacy Policy have to be read to the end
// before the agree box unlocks, and the copies shipped in the app match the
// source documents in docs/legal/.

import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/repositories/help_legal_repository.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/auth/auth_screen.dart';
import 'package:spotto/features/traveller/profile/legal_pages.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  test('app copies match docs/legal', () {
    for (final type in ['terms', 'privacy']) {
      final app = File('assets/legal/$type.md').readAsStringSync();
      final source = File('../docs/legal/$type.md').readAsStringSync();
      expect(app, source, reason: 'copy docs/legal/$type.md to app/assets/legal/$type.md');
    }
  });

  test('bundled copy takes its title from the first heading and has no version', () async {
    final doc = await bundledLegalDoc('privacy');
    expect(doc, isNotNull);
    expect(doc!.version, 0);
    expect(doc.title, 'Spotto Privacy Policy');
    expect(doc.body.startsWith('# '), isFalse);
  });

  testWidgets('a short document counts as read at once', (tester) async {
    var read = 0;
    await tester.pumpWidget(MaterialApp(
      home: LegalDocPage(
        doc: const LegalDoc(type: 'terms', version: 2, title: 'Terms', body: 'Short.'),
        onReadToEnd: () => read++,
      ),
    ));
    await tester.pumpAndSettle();
    expect(read, 1);
  });

  testWidgets('a long document counts as read only at the bottom', (tester) async {
    var read = 0;
    final body = List.generate(200, (i) => 'Paragraph $i of the policy.').join('\n\n');
    await tester.pumpWidget(MaterialApp(
      home: LegalDocPage(
        doc: LegalDoc(type: 'privacy', version: 3, title: 'Privacy', body: body),
        onReadToEnd: () => read++,
      ),
    ));
    await tester.pumpAndSettle();
    expect(read, 0);

    await tester.drag(find.byType(ListView), const Offset(0, -2000));
    await tester.pumpAndSettle();
    expect(read, 0);

    await tester.drag(find.byType(ListView), const Offset(0, -100000));
    await tester.pumpAndSettle();
    expect(read, 1);

    // Only once, even when scrolled again.
    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.drag(find.byType(ListView), const Offset(0, -300));
    await tester.pumpAndSettle();
    expect(read, 1);
  });

  testWidgets('the sign-up agree box is locked until both are read', (tester) async {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
      const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
      (call) async => null,
    );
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

    final box = tester.widget<Checkbox>(find.byType(Checkbox));
    expect(box.value, isFalse);
    expect(box.onChanged, isNull);
  });
}
