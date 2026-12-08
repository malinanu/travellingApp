// What a widget that threw during build shows instead of Flutter's default.
//
// In release builds Flutter replaces such a widget with a plain grey box and
// hides the error, which on a sideloaded iPhone (no console attached) leaves
// nothing to go on. This shows the error and lets the tester copy it.

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

/// Builds the replacement for a widget whose build threw: set as
/// [ErrorWidget.builder] in main().
Widget buildErrorFallback(FlutterErrorDetails details) => BuildErrorFallback(details: details);

/// The error card. It brings its own [Directionality] and [Material], so it
/// works wherever in the tree the failing widget was, even above the app's
/// MaterialApp.
class BuildErrorFallback extends StatefulWidget {
  const BuildErrorFallback({super.key, required this.details});

  final FlutterErrorDetails details;

  /// The text copied by "Copy details": the error and the top of the stack.
  static String report(FlutterErrorDetails details, {int frames = 12}) {
    final stack = (details.stack?.toString() ?? '').split('\n').where((l) => l.trim().isNotEmpty).take(frames).join('\n');
    return [
      details.exceptionAsString(),
      if (details.context != null) 'While ${details.context}',
      if (stack.isNotEmpty) stack,
    ].join('\n\n');
  }

  @override
  State<BuildErrorFallback> createState() => _BuildErrorFallbackState();
}

class _BuildErrorFallbackState extends State<BuildErrorFallback> {
  bool _copied = false;

  @override
  Widget build(BuildContext context) {
    final summary = widget.details.exceptionAsString();
    return Directionality(
      textDirection: TextDirection.ltr,
      child: Material(
        color: const Color(0xFFFAF5EC),
        child: SafeArea(
          child: SingleChildScrollView(
            padding: const EdgeInsets.all(20),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                const Text(
                  'This screen hit an error',
                  style: TextStyle(fontSize: 17, fontWeight: FontWeight.w800, color: Color(0xFF123D3A)),
                ),
                const SizedBox(height: 8),
                Text(
                  summary,
                  key: const Key('build_error_summary'),
                  maxLines: 8,
                  overflow: TextOverflow.ellipsis,
                  style: const TextStyle(fontSize: 13, color: Color(0xFF123D3A)),
                ),
                const SizedBox(height: 12),
                TextButton.icon(
                  key: const Key('build_error_copy'),
                  onPressed: () async {
                    await Clipboard.setData(ClipboardData(text: BuildErrorFallback.report(widget.details)));
                    if (mounted) setState(() => _copied = true);
                  },
                  icon: Icon(_copied ? Icons.check : Icons.copy, size: 18),
                  label: Text(_copied ? 'Copied' : 'Copy details'),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
