import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/features/traveller/guide/guide_sources.dart';

void main() {
  group('GuideWebSources.parse', () {
    test('keeps http(s) sources, falls back to the host for a title', () {
      final s = GuideWebSources.parse([
        {'title': 'sltda.gov.lk', 'url': 'https://example.invalid/a'},
        {'title': '', 'url': 'https://news.example.lk/perahera'},
        {'title': 'bad', 'url': 'javascript:alert(1)'},
        {'title': 'no url'},
        'not a map',
      ], ['Kandy Esala Perahera 2026 dates']);
      expect(s.sources.map((e) => e.title), ['sltda.gov.lk', 'news.example.lk']);
      expect(s.queries, ['Kandy Esala Perahera 2026 dates']);
    });

    test('older servers send nothing: no sources', () {
      expect(GuideWebSources.parse(null, null).isEmpty, isTrue);
      expect(GuideWebSources.fromPayload({'type': 'plan'}).isEmpty, isTrue);
    });

    test('a stored message keeps its sources in the payload', () {
      final s = GuideWebSources.fromPayload({
        'type': '',
        'sources': [
          {'title': 'a', 'url': 'https://example.invalid/a'},
        ],
        'searchQueries': ['q'],
      });
      expect(s.sources.single.url.toString(), 'https://example.invalid/a');
      expect(s.queries, ['q']);
    });
  });

  testWidgets('sources show as tappable links under the reply', (tester) async {
    final opened = <Uri>[];
    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: GuideSourceLinks(
          sources: GuideWebSources.parse([
            {'title': 'sltda.gov.lk', 'url': 'https://example.invalid/a'},
          ], ['Ella train times']),
          onOpen: (u) async => opened.add(u),
        ),
      ),
    ));
    expect(find.text('Sources'), findsOneWidget);
    await tester.tap(find.text('sltda.gov.lk'));
    expect(opened.single.toString(), 'https://example.invalid/a');
    await tester.tap(find.text('Google: Ella train times'));
    expect(opened.last.host, 'www.google.com');
    expect(opened.last.queryParameters['q'], 'Ella train times');
  });

  testWidgets('no sources, nothing shown', (tester) async {
    await tester.pumpWidget(const MaterialApp(home: GuideSourceLinks(sources: GuideWebSources.empty)));
    expect(find.text('Sources'), findsNothing);
  });
}
