// Traveller support tickets (/me/support): open a ticket about a booking, a
// payment, the account or a place, then talk to the Spotto team in a
// thread. Replies arrive as a push that opens the ticket.

import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'repositories.dart';

/// Ticket categories, in the order the form lists them.
const supportCategories = <String, String>{
  'booking': 'Booking',
  'payment': 'Payment or refund',
  'account': 'My account',
  'place_info': 'Place info',
  'other': 'Something else',
};

class SupportTicket {
  final String id;
  final String subject;
  final String category;
  final String status; // open | answered | closed
  final String bookingId;
  final String bookingCode;
  final String placeName;
  final DateTime updatedAt;

  const SupportTicket({
    required this.id,
    required this.subject,
    required this.category,
    required this.status,
    this.bookingId = '',
    this.bookingCode = '',
    this.placeName = '',
    required this.updatedAt,
  });

  factory SupportTicket.fromJson(Map<String, dynamic> j) => SupportTicket(
        id: j['id'] as String? ?? '',
        subject: j['subject'] as String? ?? '',
        category: j['category'] as String? ?? 'other',
        status: j['status'] as String? ?? 'open',
        bookingId: j['bookingId'] as String? ?? '',
        bookingCode: j['bookingCode'] as String? ?? '',
        placeName: j['placeName'] as String? ?? '',
        updatedAt: DateTime.tryParse(j['updatedAt'] as String? ?? '')?.toLocal() ?? DateTime.now(),
      );

  /// What the traveller sees for the status.
  String get statusLabel => switch (status) {
        'answered' => 'Replied',
        'closed' => 'Resolved',
        _ => 'Waiting for us',
      };
}

class SupportMessage {
  final String id;
  final bool fromStaff;
  final String authorName;
  final String body;
  final String attachmentUrl;
  final DateTime createdAt;

  const SupportMessage({
    required this.id,
    required this.fromStaff,
    this.authorName = '',
    required this.body,
    this.attachmentUrl = '',
    required this.createdAt,
  });

  factory SupportMessage.fromJson(Map<String, dynamic> j) => SupportMessage(
        id: j['id'] as String? ?? '',
        fromStaff: j['authorKind'] == 'staff',
        authorName: j['authorName'] as String? ?? '',
        body: j['body'] as String? ?? '',
        attachmentUrl: j['attachmentUrl'] as String? ?? '',
        createdAt: DateTime.tryParse(j['createdAt'] as String? ?? '')?.toLocal() ?? DateTime.now(),
      );
}

class SupportThread {
  final SupportTicket ticket;
  final List<SupportMessage> messages;
  const SupportThread(this.ticket, this.messages);

  factory SupportThread.fromJson(Map<String, dynamic> j) => SupportThread(
        SupportTicket.fromJson((j['ticket'] as Map).cast<String, dynamic>()),
        [for (final m in (j['messages'] as List? ?? const [])) SupportMessage.fromJson((m as Map).cast<String, dynamic>())],
      );
}

/// The traveller's tickets, newest activity first.
final supportTicketsProvider = FutureProvider.autoDispose<List<SupportTicket>>((ref) async {
  final res = await ref.read(apiProvider).dio.get('/me/support');
  return [for (final t in (res.data as List? ?? const [])) SupportTicket.fromJson((t as Map).cast<String, dynamic>())];
});

/// One ticket and its messages.
final supportThreadProvider = FutureProvider.autoDispose.family<SupportThread, String>((ref, id) async {
  final res = await ref.read(apiProvider).dio.get('/me/support/$id');
  return SupportThread.fromJson((res.data as Map).cast<String, dynamic>());
});

class SupportRepository {
  final Ref ref;
  SupportRepository(this.ref);

  /// Opens a ticket; returns its thread. Throws on failure (show it with
  /// ApiClient.errorMessage).
  Future<SupportThread> create({
    required String category,
    required String message,
    String? bookingId,
    String? attachmentMediaId,
  }) async {
    final res = await ref.read(apiProvider).dio.post('/me/support', data: {
      'category': category,
      'message': message,
      'bookingId': ?bookingId,
      'attachmentMediaId': ?attachmentMediaId,
    });
    ref.invalidate(supportTicketsProvider);
    return SupportThread.fromJson((res.data as Map).cast<String, dynamic>());
  }

  /// Adds the traveller's reply to a ticket.
  Future<void> reply(String ticketId, String message, {String? attachmentMediaId}) async {
    await ref.read(apiProvider).dio.post('/me/support/$ticketId/reply', data: {
      'message': message,
      'attachmentMediaId': ?attachmentMediaId,
    });
    ref.invalidate(supportThreadProvider(ticketId));
    ref.invalidate(supportTicketsProvider);
  }
}

final supportRepositoryProvider = Provider<SupportRepository>((ref) => SupportRepository(ref));
