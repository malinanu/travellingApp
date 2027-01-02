// Contact support: the traveller's tickets, a form to open one (with an
// optional booking and screenshot), and each ticket's conversation. Opened
// from Help & support, and from a "support replied" push.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:image_picker/image_picker.dart';

import '../../../core/api/api_client.dart';
import '../../../core/api/upload_service.dart';
import '../../../core/theme/palette.dart';
import '../../../data/models/models.dart';
import '../../../data/repositories/repositories.dart';
import '../../../data/repositories/support_repository.dart';
import 'package:spotto/core/brand.g.dart';
import 'package:spotto/core/widgets/load_states.dart';

String _when(DateTime t) {
  final d = DateTime.now().difference(t);
  if (d.inMinutes < 1) return 'just now';
  if (d.inHours < 1) return '${d.inMinutes} min ago';
  if (d.inDays < 1) return '${d.inHours} h ago';
  if (d.inDays < 7) return '${d.inDays} d ago';
  return '${t.day}/${t.month}/${t.year}';
}

Color _statusColor(String status) => switch (status) {
      'answered' => SpottoColors.accent,
      'closed' => SpottoColors.muted,
      _ => SpottoColors.inkSoft,
    };

class SupportScreen extends ConsumerWidget {
  const SupportScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final text = Theme.of(context).textTheme;
    final tickets = ref.watch(supportTicketsProvider);
    return Scaffold(
      backgroundColor: SpottoColors.sand,
      appBar: AppBar(
        title: const Text('Contact support', style: TextStyle(fontWeight: FontWeight.bold)),
        backgroundColor: Colors.transparent,
        elevation: 0,
      ),
      floatingActionButton: FloatingActionButton.extended(
        backgroundColor: SpottoColors.accent,
        icon: const Icon(Icons.edit_outlined, color: Colors.white),
        label: const Text('New request', style: TextStyle(color: Colors.white, fontWeight: FontWeight.bold)),
        onPressed: () => Navigator.of(context).push(MaterialPageRoute(builder: (_) => const NewSupportTicketScreen())),
      ),
      body: RefreshIndicator(
        onRefresh: () => ref.refresh(supportTicketsProvider.future),
        child: tickets.when(
          loading: () => const PlaceholderList(),
          // Inside a ListView so pull to refresh still works.
          error: (e, _) => ListView(children: [
            SizedBox(
              height: 360,
              child: LoadErrorView(
                title: "Couldn't load your requests",
                message: ApiClient.errorMessage(e),
                onRetry: () => ref.invalidate(supportTicketsProvider),
              ),
            ),
          ]),
          data: (list) => list.isEmpty
              ? ListView(children: [
                  Padding(
                    padding: const EdgeInsets.fromLTRB(24, 48, 24, 24),
                    child: Text(
                      'Questions about a booking, a refund or your account? Send us a request and the $kBrandName team will reply here.',
                      textAlign: TextAlign.center,
                      style: text.bodyMedium?.copyWith(color: SpottoColors.inkSoft),
                    ),
                  ),
                ])
              : ListView.separated(
                  padding: const EdgeInsets.fromLTRB(16, 8, 16, 96),
                  itemCount: list.length,
                  separatorBuilder: (_, _) => const SizedBox(height: 10),
                  itemBuilder: (context, i) {
                    final t = list[i];
                    return Material(
                      color: Colors.white,
                      borderRadius: BorderRadius.circular(18),
                      child: ListTile(
                        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(18)),
                        title: Text(t.subject, maxLines: 2, overflow: TextOverflow.ellipsis, style: text.titleSmall),
                        subtitle: Text(
                          '${supportCategories[t.category] ?? 'Question'} · ${_when(t.updatedAt)}',
                          style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                        ),
                        trailing: Text(t.statusLabel,
                            style: text.labelMedium?.copyWith(color: _statusColor(t.status), fontWeight: FontWeight.bold)),
                        onTap: () => Navigator.of(context)
                            .push(MaterialPageRoute(builder: (_) => SupportThreadScreen(ticketId: t.id))),
                      ),
                    );
                  },
                ),
        ),
      ),
    );
  }
}

class NewSupportTicketScreen extends ConsumerStatefulWidget {
  const NewSupportTicketScreen({super.key});

  @override
  ConsumerState<NewSupportTicketScreen> createState() => _NewSupportTicketScreenState();
}

class _NewSupportTicketScreenState extends ConsumerState<NewSupportTicketScreen> {
  final _message = TextEditingController();
  String _category = 'booking';
  String? _bookingId;
  XFile? _screenshot;
  bool _sending = false;

  @override
  void dispose() {
    _message.dispose();
    super.dispose();
  }

  void _snack(String m) {
    if (!mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(m)));
  }

  Future<void> _pickScreenshot() async {
    final file = await ImagePicker().pickImage(source: ImageSource.gallery, maxWidth: 1600, imageQuality: 85);
    if (file != null && mounted) setState(() => _screenshot = file);
  }

  /// Uploads the screenshot (owner: this user, role "support") and returns
  /// its media id.
  Future<String?> _uploadScreenshot() async {
    final file = _screenshot;
    if (file == null) return null;
    final userId = ref.read(meProvider)?['id'] as String? ?? '';
    final contentType = mimeForUpload(file.mimeType, file.name);
    if (userId.isEmpty || contentType == null) throw Exception('That image type isn’t supported.');
    final media = await ref.read(uploadServiceProvider).upload(
          bytes: await file.readAsBytes(),
          contentType: contentType,
          ownerType: 'user',
          ownerId: userId,
          role: 'support',
        );
    return media['id'] as String?;
  }

  Future<void> _send() async {
    final message = _message.text.trim();
    if (message.isEmpty || _sending) return;
    setState(() => _sending = true);
    try {
      String? mediaId;
      try {
        mediaId = await _uploadScreenshot();
      } catch (e, st) {
        logFailure('support: upload screenshot', e, stack: st);
        _snack("Couldn't upload the screenshot. Remove it or try again.");
        return;
      }
      final thread = await ref.read(supportRepositoryProvider).create(
            category: _category,
            message: message,
            bookingId: _bookingId,
            attachmentMediaId: mediaId,
          );
      if (!mounted) return;
      Navigator.of(context).pushReplacement(
        MaterialPageRoute(builder: (_) => SupportThreadScreen(ticketId: thread.ticket.id)),
      );
    } catch (e) {
      _snack(ApiClient.errorMessage(e));
    } finally {
      if (mounted) setState(() => _sending = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final bookings = ref.watch(bookingsProvider);
    final showBookings = (_category == 'booking' || _category == 'payment') && bookings.isNotEmpty;
    return Scaffold(
      backgroundColor: SpottoColors.sand,
      appBar: AppBar(
        title: const Text('New request', style: TextStyle(fontWeight: FontWeight.bold)),
        backgroundColor: Colors.transparent,
        elevation: 0,
      ),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.fromLTRB(16, 8, 16, 24),
          children: [
            Text('What is it about?', style: text.titleSmall),
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                for (final e in supportCategories.entries)
                  ChoiceChip(
                    label: Text(e.value),
                    selected: _category == e.key,
                    onSelected: (_) => setState(() => _category = e.key),
                  ),
              ],
            ),
            if (showBookings) ...[
              const SizedBox(height: 18),
              DropdownButtonFormField<String?>(
                initialValue: _bookingId,
                isExpanded: true,
                decoration: const InputDecoration(labelText: 'Booking (optional)'),
                items: [
                  const DropdownMenuItem<String?>(value: null, child: Text('Not about a booking')),
                  for (final Booking b in bookings.take(20))
                    DropdownMenuItem<String?>(
                      value: b.id,
                      child: Text(
                        '${b.code} · ${b.vendorName.isNotEmpty ? b.vendorName : b.serviceName}',
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                ],
                onChanged: (v) => setState(() => _bookingId = v),
              ),
            ],
            const SizedBox(height: 18),
            TextField(
              controller: _message,
              minLines: 5,
              maxLines: 10,
              maxLength: 2000,
              textCapitalization: TextCapitalization.sentences,
              decoration: const InputDecoration(
                labelText: 'How can we help?',
                alignLabelWithHint: true,
              ),
              onChanged: (_) => setState(() {}),
            ),
            Align(
              alignment: Alignment.centerLeft,
              child: TextButton.icon(
                onPressed: _sending
                    ? null
                    : _screenshot == null
                        ? _pickScreenshot
                        : () => setState(() => _screenshot = null),
                icon: Icon(_screenshot == null ? Icons.image_outlined : Icons.close),
                label: Text(_screenshot == null ? 'Add a screenshot' : 'Remove ${_screenshot!.name}',
                    overflow: TextOverflow.ellipsis),
              ),
            ),
            const SizedBox(height: 12),
            FilledButton(
              onPressed: _sending || _message.text.trim().isEmpty ? null : _send,
              style: FilledButton.styleFrom(backgroundColor: SpottoColors.accent, minimumSize: const Size.fromHeight(48)),
              child: _sending
                  ? const SizedBox(width: 18, height: 18, child: CircularProgressIndicator(color: Colors.white, strokeWidth: 2))
                  : const Text('Send'),
            ),
          ],
        ),
      ),
    );
  }
}

class SupportThreadScreen extends ConsumerStatefulWidget {
  final String ticketId;
  const SupportThreadScreen({super.key, required this.ticketId});

  @override
  ConsumerState<SupportThreadScreen> createState() => _SupportThreadScreenState();
}

class _SupportThreadScreenState extends ConsumerState<SupportThreadScreen> {
  final _reply = TextEditingController();
  bool _sending = false;

  @override
  void dispose() {
    _reply.dispose();
    super.dispose();
  }

  Future<void> _send() async {
    final message = _reply.text.trim();
    if (message.isEmpty || _sending) return;
    setState(() => _sending = true);
    try {
      await ref.read(supportRepositoryProvider).reply(widget.ticketId, message);
      _reply.clear();
    } catch (e) {
      if (mounted) ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(ApiClient.errorMessage(e))));
    } finally {
      if (mounted) setState(() => _sending = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final thread = ref.watch(supportThreadProvider(widget.ticketId));
    return Scaffold(
      backgroundColor: SpottoColors.sand,
      appBar: AppBar(
        title: Text(thread.value?.ticket.subject ?? 'Request',
            maxLines: 1, overflow: TextOverflow.ellipsis, style: const TextStyle(fontWeight: FontWeight.bold)),
        backgroundColor: Colors.transparent,
        elevation: 0,
      ),
      body: SafeArea(
        child: Column(
          children: [
            Expanded(
              child: thread.when(
                loading: () => const PlaceholderList(rows: 3),
                error: (e, _) => LoadErrorView(
                  title: "Couldn't load this request",
                  message: ApiClient.errorMessage(e),
                  onRetry: () => ref.invalidate(supportThreadProvider(widget.ticketId)),
                ),
                data: (t) => RefreshIndicator(
                  onRefresh: () => ref.refresh(supportThreadProvider(widget.ticketId).future),
                  child: ListView(
                    padding: const EdgeInsets.fromLTRB(16, 8, 16, 16),
                    children: [
                      Text(
                        [
                          t.ticket.statusLabel,
                          if (t.ticket.bookingCode.isNotEmpty) 'Booking ${t.ticket.bookingCode}',
                          if (t.ticket.placeName.isNotEmpty) t.ticket.placeName,
                        ].join(' · '),
                        style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                      ),
                      const SizedBox(height: 12),
                      for (final m in t.messages) _Bubble(message: m),
                    ],
                  ),
                ),
              ),
            ),
            Padding(
              padding: const EdgeInsets.fromLTRB(12, 4, 8, 8),
              child: Row(
                children: [
                  Expanded(
                    child: TextField(
                      controller: _reply,
                      minLines: 1,
                      maxLines: 5,
                      maxLength: 2000,
                      textCapitalization: TextCapitalization.sentences,
                      decoration: const InputDecoration(hintText: 'Write a reply', counterText: ''),
                      onChanged: (_) => setState(() {}),
                    ),
                  ),
                  IconButton(
                    tooltip: 'Send',
                    onPressed: _sending || _reply.text.trim().isEmpty ? null : _send,
                    icon: _sending
                        ? const SizedBox(width: 18, height: 18, child: CircularProgressIndicator(strokeWidth: 2))
                        : const Icon(Icons.send, color: SpottoColors.accent),
                  ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _Bubble extends StatelessWidget {
  final SupportMessage message;
  const _Bubble({required this.message});

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final staff = message.fromStaff;
    return Align(
      alignment: staff ? Alignment.centerLeft : Alignment.centerRight,
      child: Container(
        constraints: BoxConstraints(maxWidth: MediaQuery.of(context).size.width * 0.8),
        margin: const EdgeInsets.only(bottom: 10),
        padding: const EdgeInsets.all(12),
        decoration: BoxDecoration(
          color: staff ? Colors.white : SpottoColors.accent.withValues(alpha: 0.12),
          borderRadius: BorderRadius.circular(16),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              '${staff ? (message.authorName.isNotEmpty ? message.authorName : '$kBrandName support') : 'You'} · ${_when(message.createdAt)}',
              style: text.labelSmall?.copyWith(color: SpottoColors.muted),
            ),
            const SizedBox(height: 4),
            SelectableText(message.body, style: text.bodyMedium),
            if (message.attachmentUrl.isNotEmpty) ...[
              const SizedBox(height: 8),
              ClipRRect(
                borderRadius: BorderRadius.circular(10),
                child: Image.network(
                  resolveMediaUrl(message.attachmentUrl),
                  height: 160,
                  fit: BoxFit.cover,
                  errorBuilder: (_, _, _) => Text('Screenshot attached', style: text.bodySmall),
                ),
              ),
            ],
          ],
        ),
      ),
    );
  }
}
