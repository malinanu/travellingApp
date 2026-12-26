// Legal documents published from the admin panel (Help centre & legal):
// the in-app reader, and the "we've updated our Terms" prompt that asks a
// signed-in traveller to accept each new Terms version once.

import 'dart:async';

import 'package:flutter/material.dart';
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

class LegalDocPage extends StatelessWidget {
  final LegalDoc doc;
  const LegalDocPage({super.key, required this.doc});

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final at = doc.publishedAt;
    return Scaffold(
      appBar: AppBar(title: Text(doc.title)),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.fromLTRB(20, 12, 20, 32),
          children: [
            Text(
              'Version ${doc.version}${at == null ? '' : ' · updated ${at.day}/${at.month}/${at.year}'}',
              style: text.bodySmall?.copyWith(color: SpottoColors.muted),
            ),
            const SizedBox(height: 14),
            HelpMarkdown(doc.body),
          ],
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

  Future<void> _read() async {
    final doc = await ref.read(legalDocProvider(widget.status.type).future);
    if (!mounted || doc == null) return;
    await Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => LegalDocPage(doc: doc)));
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
              'Please read version ${st.currentVersion} and accept it to keep using the app.',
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
          FilledButton(onPressed: _saving ? null : _accept, child: Text(_saving ? 'Saving…' : 'Accept')),
        ],
      ),
    );
  }
}
