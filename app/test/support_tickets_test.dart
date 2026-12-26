import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/share/incoming_links.dart';
import 'package:spotto/data/repositories/support_repository.dart';
import 'package:spotto/features/traveller/profile/support_screen.dart';

void main() {
  test('a support thread parses and labels statuses for travellers', () {
    final t = SupportThread.fromJson({
      'ticket': {
        'id': 'tkt_1',
        'subject': 'Payment: Where is my refund?',
        'category': 'payment',
        'status': 'answered',
        'bookingCode': 'ABC123',
        'updatedAt': '2026-12-25T10:00:00Z',
      },
      'messages': [
        {'id': 'm1', 'authorKind': 'user', 'body': 'Where is my refund?', 'createdAt': '2026-12-25T09:00:00Z'},
        {'id': 'm2', 'authorKind': 'staff', 'authorName': 'Spotto support', 'body': 'Sent today.', 'createdAt': '2026-12-25T10:00:00Z'},
      ],
    });
    expect(t.ticket.statusLabel, 'Replied');
    expect(t.ticket.bookingCode, 'ABC123');
    expect(t.messages.map((m) => m.fromStaff), [false, true]);
    expect(SupportTicket.fromJson({'id': 'x', 'status': 'open'}).statusLabel, 'Waiting for us');
    expect(SupportTicket.fromJson({'id': 'x', 'status': 'closed'}).statusLabel, 'Resolved');
  });

  test('a support reply push opens its ticket, and only a clean id', () {
    expect(IncomingLinks.notificationRoute({'type': 'support_reply', 'ticketId': 'tkt_ab12'}), '/t/support/tkt_ab12');
    expect(IncomingLinks.notificationRoute({'type': 'support_reply', 'ticketId': '../admin'}), isNull);
    expect(IncomingLinks.notificationRoute({'type': 'support_reply'}), isNull);
    expect(IncomingLinks.notificationRoute({'type': 'inspiration_ready', 'linkId': 'l1'}), '/t/inspiration/l1');
  });

  testWidgets('Contact support lists the traveller\'s requests', (tester) async {
    await tester.pumpWidget(ProviderScope(
      overrides: [
        supportTicketsProvider.overrideWith((ref) async => [
              SupportTicket(
                id: 'tkt_1',
                subject: 'Booking: Wrong time',
                category: 'booking',
                status: 'answered',
                updatedAt: DateTime.now().subtract(const Duration(hours: 2)),
              ),
            ]),
      ],
      child: const MaterialApp(home: SupportScreen()),
    ));
    await tester.pump(const Duration(milliseconds: 100));
    expect(find.text('Booking: Wrong time'), findsOneWidget);
    expect(find.text('Replied'), findsOneWidget);
    expect(find.text('New request'), findsOneWidget);
  });
}
