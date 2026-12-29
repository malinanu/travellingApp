// Legal documents published from the admin panel (Help centre & legal):
// the in-app reader, and the "we've updated our Terms" prompt that asks a
// signed-in traveller to accept each new Terms version once.

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart' show rootBundle;
import 'package:flutter_markdown_plus/flutter_markdown_plus.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../../core/theme/palette.dart';
import '../../../data/repositories/help_legal_repository.dart';
import '../../../data/repositories/repositories.dart';

/// Markdown from the help centre, with links opening outside the app.
class HelpMarkdown extends StatelessWidget {
  final String data;
  final TextStyle? style;
  const HelpMarkdown(this.data, {super.key, this.style});

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return MarkdownBody(
      data: data,
      onTapLink: (text, href, title) {
        final uri = href == null ? null : Uri.tryParse(href);
        if (uri == null || !{'http', 'https', 'mailto'}.contains(uri.scheme)) return;
        unawaited(launchUrl(uri, mode: LaunchMode.externalApplication));
      },
      imageBuilder: (_, _, _) => const SizedBox.shrink(),
      styleSheet: MarkdownStyleSheet.fromTheme(theme).copyWith(
        p: style ?? theme.textTheme.bodyMedium?.copyWith(color: SpottoColors.inkSoft, height: 1.5),
        a: const TextStyle(color: SpottoColors.accent, decoration: TextDecoration.underline),
      ),
    );
  }
}

/// Opens the published version of [type] in the app, or [fallbackUrl] (the
/// website copy) when none is published or it can't be loaded.
Future<void> openLegalDoc(
  BuildContext context,
  WidgetRef ref,
  String type, {
  required String fallbackUrl,
  required Future<void> Function(BuildContext, String) openExternal,
}) async {
  final doc = await ref.read(legalDocProvider(type).future);
  if (!context.mounted) return;
  if (doc == null) {
    await openExternal(context, fallbackUrl);
    return;
  }
  await Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => LegalDocPage(doc: doc)));
}

/// The copy of [type] that ships inside the app (assets/legal/), used at
/// sign-up when no version is published yet or the server can't be reached.
/// Version 0: it stands for no published version, so nothing is recorded.
Future<LegalDoc?> bundledLegalDoc(String type) async {
  try {
    final raw = await rootBundle.loadString('assets/legal/$type.md');
    var title = '';
    var body = raw;
    final firstLine = raw.split('\n').first;
    if (firstLine.startsWith('# ')) {
      title = firstLine.substring(2).trim();
      body = raw.substring(firstLine.length).trimLeft();
    }
    return LegalDoc(type: type, version: 0, title: title, body: body);
  } catch (e) {
    debugPrint('bundledLegalDoc($type): $e');
    return null;
  }
}

/// Opens [type] for reading to the end: the published version, else the
/// copy inside the app. Returns the version shown (0 for the app's copy)
/// once the reader has scrolled to the bottom, or null when they left
/// before the end or nothing could be opened.
Future<int?> readLegalDocToEnd(BuildContext context, WidgetRef ref, String type, {bool publishedOnly = false}) async {
  final published = await ref
      .read(legalDocProvider(type).future)
      .timeout(const Duration(seconds: 4), onTimeout: () => null);
  final doc = published ?? (publishedOnly ? null : await bundledLegalDoc(type));
  if (!context.mounted || doc == null) return null;
  var reachedEnd = false;
  await Navigator.of(context).push(MaterialPageRoute<void>(
    builder: (_) => LegalDocPage(doc: doc, onReadToEnd: () => reachedEnd = true),
  ));
  return reachedEnd ? doc.version : null;
}

class LegalDocPage extends StatefulWidget {
  final LegalDoc doc;

  /// Called once, when the reader reaches the bottom of the document (at
  /// once when it fits on one screen).
  final VoidCallback? onReadToEnd;
  const LegalDocPage({super.key, required this.doc, this.onReadToEnd});

  @override
  State<LegalDocPage> createState() => _LegalDocPageState();
}

class _LegalDocPageState extends State<LegalDocPage> {
  /// How close to the bottom counts as the end, in logical pixels.
  static const _endSlack = 48.0;
  final _scroll = ScrollController();
  bool _reported = false;

  @override
  void initState() {
    super.initState();
    if (widget.onReadToEnd != null) {
      WidgetsBinding.instance.addPostFrameCallback((_) => _checkEnd());
    }
  }

  @override
  void dispose() {
    _scroll.dispose();
    super.dispose();
  }

  void _checkEnd([ScrollMetrics? m]) {
    if (_reported || widget.onReadToEnd == null) return;
    final metrics = m ?? (_scroll.hasClients ? _scroll.position : null);
    if (metrics == null || !metrics.hasContentDimensions) return;
    if (metrics.extentAfter <= _endSlack) {
      _reported = true;
      widget.onReadToEnd!();
    }
  }

  @override
  Widget build(BuildContext context) {
    final doc = widget.doc;
    final text = Theme.of(context).textTheme;
    final at = doc.publishedAt;
    final version = doc.version > 0
        ? 'Version ${doc.version}${at == null ? '' : ' · updated ${at.day}/${at.month}/${at.year}'}'
        : null;
    return Scaffold(
      appBar: AppBar(title: Text(doc.title.isEmpty ? (doc.type == 'privacy' ? 'Privacy Policy' : 'Terms of Use') : doc.title)),
      body: SafeArea(
        child: NotificationListener<Notification>(
          onNotification: (n) {
            if (n is ScrollNotification) _checkEnd(n.metrics);
            if (n is ScrollMetricsNotification) _checkEnd(n.metrics);
            return false;
          },
          child: ListView(
            controller: _scroll,
            padding: const EdgeInsets.fromLTRB(20, 12, 20, 32),
            children: [
              if (version != null) ...[
                Text(version, style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
                const SizedBox(height: 14),
              ],
              HelpMarkdown(doc.body),
            ],
          ),
        ),
      ),
    );
  }
}

/// Wraps the signed-in app. On open and on resume it asks the server
/// whether a newer Terms version needs accepting and, if so, shows a
/// dialog that stays until the traveller accepts. Offline: asks later.
class LegalAcceptPrompt extends ConsumerStatefulWidget {
  final Widget child;
  const LegalAcceptPrompt({super.key, required this.child});

  @override
  ConsumerState<LegalAcceptPrompt> createState() => _LegalAcceptPromptState();
}

class _LegalAcceptPromptState extends ConsumerState<LegalAcceptPrompt> {
  AppLifecycleListener? _lifecycle;
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    _lifecycle = AppLifecycleListener(onResume: () => unawaited(_check()));
    WidgetsBinding.instance.addPostFrameCallback((_) => unawaited(_check()));
  }

  @override
  void dispose() {
    _lifecycle?.dispose();
    super.dispose();
  }

  Future<void> _check() async {
    if (_busy || !mounted || !ref.read(authProvider)) return;
    _busy = true;
    try {
      final LegalStatus st;
      try {
        st = await ref.read(legalApiProvider).status();
      } catch (_) {
        return; // offline or signed out: ask on a later open
      }
      if (!mounted || !st.required) return;
      await showDialog<void>(
        context: context,
        barrierDismissible: false,
        builder: (_) => LegalAcceptDialog(status: st),
      );
    } finally {
      _busy = false;
    }
  }

  @override
  Widget build(BuildContext context) {
    // Signing in while the app is open (the shell is already up).
    ref.listen<bool>(authProvider, (was, now) {
      if (now && was != true) unawaited(_check());
    });
    return widget.child;
  }
}

class LegalAcceptDialog extends ConsumerStatefulWidget {
  final LegalStatus status;
  const LegalAcceptDialog({super.key, required this.status});

  @override
  ConsumerState<LegalAcceptDialog> createState() => _LegalAcceptDialogState();
}

class _LegalAcceptDialogState extends ConsumerState<LegalAcceptDialog> {
  bool _saving = false;
  bool _readToEnd = false;
  String? _error;

  Future<void> _accept() async {
    setState(() {
      _saving = true;
      _error = null;
    });
    final err = await ref.read(legalApiProvider).accept(widget.status.type, widget.status.currentVersion);
    if (!mounted) return;
    if (err == null) {
      Navigator.of(context).pop();
      return;
    }
    setState(() {
      _saving = false;
      _error = err;
    });
  }

  /// Accept unlocks once the current version has been read to the end.
  Future<void> _read() async {
    final st = widget.status;
    final read = await readLegalDocToEnd(context, ref, st.type, publishedOnly: true);
    if (!mounted || read == null || read != st.currentVersion) return;
    setState(() => _readToEnd = true);
  }

  @override
  Widget build(BuildContext context) {
    final st = widget.status;
    final text = Theme.of(context).textTheme;
    return PopScope(
      canPop: false,
      child: AlertDialog(
        title: Text("We've updated our ${st.title.isEmpty ? 'Terms of use' : st.title}"),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            if (st.changeNote.isNotEmpty) ...[
              Text(st.changeNote, style: text.bodyMedium),
              const SizedBox(height: 10),
            ],
            Text(
              _readToEnd
                  ? 'Thanks for reading. Accept version ${st.currentVersion} to keep using the app.'
                  : 'Please read version ${st.currentVersion} to the end, then accept it to keep using the app.',
              style: text.bodyMedium?.copyWith(color: SpottoColors.inkSoft),
            ),
            if (_error != null) ...[
              const SizedBox(height: 10),
              Text(_error!, style: text.bodySmall?.copyWith(color: SpottoColors.coral)),
            ],
          ],
        ),
        actions: [
          TextButton(onPressed: _saving ? null : _read, child: const Text('Read')),
          FilledButton(onPressed: _saving || !_readToEnd ? null : _accept, child: Text(_saving ? 'Saving…' : 'Accept')),
        ],
      ),
    );
  }
}
