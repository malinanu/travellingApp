import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/share/incoming_links.dart';

void main() {
  test('campaign pushes open only in-app traveller or vendor paths', () {
    expect(IncomingLinks.campaignRoute({'route': '/t'}), '/t');
    expect(IncomingLinks.campaignRoute({'route': '/t/events'}), '/t/events');
    expect(IncomingLinks.campaignRoute({'route': '/t/search?q=beach'}), '/t/search?q=beach');
    expect(IncomingLinks.campaignRoute({'route': '/v/offers'}), '/v/offers');
    expect(IncomingLinks.campaignRoute({}), isNull);
    expect(IncomingLinks.campaignRoute({'route': 'https://evil.example'}), isNull);
    expect(IncomingLinks.campaignRoute({'route': '/admin'}), isNull);
    expect(IncomingLinks.campaignRoute({'route': '/t/../admin'}), isNull);
    expect(IncomingLinks.campaignRoute({'route': 42}), isNull);
  });
}
