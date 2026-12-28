// Walks the traveller's AI Local Guide and Search screens the way a person
// does: type, send, read the answer. The screens run inside the real app
// (router, theme, providers, the real ApiClient); this test answers the
// calls each flow makes, in the shape the API returns (see the Go
// end-to-end tests in server/e2e, which check the API side of the same
// flows against a real server), and the rest come from the layout fixtures.

import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'layout/layout_harness.dart';

/// Answers the requests [respond] knows and passes the rest on.
class _Answer extends Interceptor {
  _Answer(this.respond);
  final (int, Object)? Function(RequestOptions) respond;
  final calls = <RequestOptions>[];

  @override
  void onRequest(RequestOptions options, RequestInterceptorHandler handler) {
    final r = respond(options);
    if (r == null) return handler.next(options);
    calls.add(options);
    final (status, body) = r;
    if (status >= 400) {
      return handler.reject(
        DioException(
          requestOptions: options,
          type: DioExceptionType.badResponse,
          response: Response(requestOptions: options, statusCode: status, data: body),
        ),
      );
    }
    handler.resolve(Response(requestOptions: options, statusCode: status, data: body));
  }
}

const _phone = LayoutSize('iphone-pro-max', Size(430, 932));

Future<void> _settle(WidgetTester tester) async {
  for (var i = 0; i < 15; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}

void main() {
  setUpAll(loadLayoutFonts);

  group('Local Guide', () {
    testWidgets('a question goes to the AI guide and its answer shows', (tester) async {
      final api = _Answer(
        (o) => o.method == 'POST' && o.path == '/guide/chat'
            ? (
                200,
                {
                  'conversationId': 'gconv_e2e',
                  'reply': 'Grind on Flower Road pulls a very good latte.',
                  'places': [],
                  'placeIds': [],
                  'suggestions': ['Somewhere quiet after?'],
                },
              )
            : null,
      );
      await pumpSpottoAt(tester, _phone, '/t/guide', answer: api);
      await _settle(tester);

      await tester.enterText(find.byType(TextField).last, 'Where can I get a good latte?');
      await tester.pump();
      await tester.tap(find.byIcon(Icons.send));
      await _settle(tester);

      expect(api.calls, hasLength(1));
      final sent = api.calls.single.data as Map;
      expect(sent['message'], 'Where can I get a good latte?');
      // The test device said no to location, so the app must say so rather
      // than send the centre of Sri Lanka as the traveller's position.
      expect(sent['locationKnown'], false);
      expect(sent.containsKey('lat'), isFalse);
      expect(find.textContaining('pulls a very good latte', findRichText: true), findsOneWidget);
      expect(find.textContaining('Where can I get a good latte?', findRichText: true), findsWidgets);

      // The follow-up stays in the same conversation.
      await tester.enterText(find.byType(TextField).last, 'And somewhere quiet after?');
      await tester.pump();
      await tester.tap(find.byIcon(Icons.send));
      await _settle(tester);
      expect(api.calls, hasLength(2));
      expect((api.calls.last.data as Map)['conversationId'], 'gconv_e2e');
    });

    testWidgets('a busy guide says so instead of failing silently', (tester) async {
      final api = _Answer(
        (o) => o.method == 'POST' && o.path == '/guide/chat'
            ? (429, {'error': 'Local Guide is busy right now — try again in a moment', 'conversationId': 'gconv_e2e'})
            : null,
      );
      await pumpSpottoAt(tester, _phone, '/t/guide', answer: api);
      await _settle(tester);

      await tester.enterText(find.byType(TextField).last, 'Any surf today?');
      await tester.pump();
      await tester.tap(find.byIcon(Icons.send));
      await _settle(tester);

      expect(find.textContaining('busy right now', findRichText: true), findsOneWidget);
    });
  });

  group('Search', () {
    testWidgets('typing a search shows the matching spots', (tester) async {
      final api = _Answer(
        (o) => o.method == 'GET' && o.path == '/search'
            ? (
                200,
                {
                  'places': ['grind', 'nook-cafe-505'],
                  'content': [],
                  'terms': ['coffee'],
                  'types': [],
                },
              )
            : null,
      );
      await pumpSpottoAt(tester, _phone, '/t/search', answer: api);
      await _settle(tester);

      await tester.enterText(find.byType(TextField).first, 'coffee');
      await tester.testTextInput.receiveAction(TextInputAction.search);
      await _settle(tester);

      expect(api.calls.map((c) => c.queryParameters['q']), contains('coffee'));
      expect(find.byKey(const ValueKey('search_place_grind')), findsOneWidget);
      expect(find.byKey(const ValueKey('search_place_nook-cafe-505')), findsOneWidget);
    });

    testWidgets('a search with no matches says so', (tester) async {
      final api = _Answer(
        (o) => o.method == 'GET' && o.path == '/search'
            ? (
                200,
                {
                  'places': [],
                  'content': [],
                  'terms': ['scuba'],
                  'types': [],
                },
              )
            : null,
      );
      await pumpSpottoAt(tester, _phone, '/t/search', answer: api);
      await _settle(tester);

      await tester.enterText(find.byType(TextField).first, 'scuba');
      await tester.testTextInput.receiveAction(TextInputAction.search);
      await _settle(tester);

      expect(api.calls, isNotEmpty);
      expect(find.text('Nothing for "scuba" yet.'), findsOneWidget);
    });
  });
}
