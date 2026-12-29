// The audio player on an audio story, with its chapters (each with a photo
// of the spot it describes, so a listener can see where in the guide they
// are) and transcript, and the mini-player that stays above the tabs while
// something is loaded (see TravellerShell).

import 'dart:math' as math;

import 'package:audio_service/audio_service.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../core/api/api_client.dart';
import '../../../core/audio/story_audio.dart';
import '../../../core/theme/palette.dart';
import '../../../core/widgets/progressive_image.dart';
import '../../../data/models/content.dart';
import 'story_widgets.dart';

/// Starts [item] (from [start] when given), reporting a failure in a snackbar.
Future<void> playStoryAudio(BuildContext context, WidgetRef ref, ContentItem item, {Duration? start}) async {
  try {
    await ref.read(audioHandlerProvider).playStory(item, start: start);
  } catch (e, st) {
    final noAudio = e is StateError && e.message == kNoStoryAudio;
    if (!noAudio) logFailure('story audio: play (post=${item.id})', e, stack: st);
    if (context.mounted) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text("Couldn't play this audio. ${noAudio ? kNoStoryAudio : 'Check your connection and try again.'}")),
      );
    }
  }
}

bool _busy(PlaybackState? s) =>
    s != null && (s.processingState == AudioProcessingState.loading || s.processingState == AudioProcessingState.buffering);

/// Index of the chapter playing at [pos], or -1 before the first.
int currentChapter(List<ContentChapter> chapters, Duration pos) {
  var at = -1;
  for (var i = 0; i < chapters.length; i++) {
    if (pos.inSeconds >= chapters[i].startSec) at = i;
  }
  return at;
}

class StoryPlayerCard extends ConsumerStatefulWidget {
  const StoryPlayerCard({super.key, required this.item});
  final ContentItem item;

  @override
  ConsumerState<StoryPlayerCard> createState() => _StoryPlayerCardState();
}

class _StoryPlayerCardState extends ConsumerState<StoryPlayerCard> {
  double? _dragging; // seconds, while the slider is held

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final item = widget.item;
    final handler = ref.watch(audioHandlerProvider);
    final nowPlaying = ref.watch(nowPlayingProvider).value;
    final state = ref.watch(playbackStateProvider).value;
    final loaded = nowPlaying?.id == item.id;
    final playing = loaded && (state?.playing ?? false) && state?.processingState != AudioProcessingState.completed;

    Future<void> toggle() async {
      if (!loaded) return playStoryAudio(context, ref, item);
      if (playing) return handler.pause();
      if (state?.processingState == AudioProcessingState.completed) await handler.seek(Duration.zero);
      if (!context.mounted) return;
      return playStoryAudio(context, ref, item);
    }

    return Container(
      padding: const EdgeInsets.fromLTRB(16, 14, 16, 12),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(20),
        border: Border.all(color: SpottoColors.line, width: 1.5),
      ),
      child: StreamBuilder<Duration>(
        stream: loaded ? handler.positionStream : const Stream.empty(),
        builder: (context, snap) {
          final total = (loaded ? handler.duration : null) ??
              (item.audioSeconds > 0 ? Duration(seconds: item.audioSeconds) : Duration.zero);
          final pos = loaded ? (snap.data ?? handler.position) : Duration.zero;
          final maxSec = total.inMilliseconds / 1000;
          final value = (_dragging ?? pos.inMilliseconds / 1000).clamp(0.0, maxSec > 0 ? maxSec : 0.0);
          final chapterIx = loaded ? currentChapter(item.chapters, pos) : -1;
          final photos = item.hasChapterPhotos;

          void jumpTo(int i) {
            final to = Duration(seconds: item.chapters[i].startSec);
            if (loaded) {
              handler.seek(to);
              if (!playing) playStoryAudio(context, ref, item);
            } else {
              playStoryAudio(context, ref, item, start: to);
            }
          }

          return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
            if (photos) ...[
              // Before playback: the first chapter, where the guide starts.
              StoryChapterHero(item: item, index: chapterIx >= 0 ? chapterIx : 0),
              const SizedBox(height: 10),
            ],
            SliderTheme(
              data: SliderTheme.of(context).copyWith(trackHeight: 4, overlayShape: SliderComponentShape.noOverlay),
              child: Slider(
                value: value.toDouble(),
                max: maxSec > 0 ? maxSec : 1,
                activeColor: SpottoColors.accent,
                inactiveColor: SpottoColors.accentTint,
                onChanged: maxSec > 0 ? (v) => setState(() => _dragging = v) : null,
                onChangeEnd: (v) async {
                  setState(() => _dragging = null);
                  final to = Duration(milliseconds: (v * 1000).round());
                  if (loaded) {
                    await handler.seek(to);
                  } else {
                    await playStoryAudio(context, ref, item, start: to);
                  }
                },
              ),
            ),
            const SizedBox(height: 6),
            Row(children: [
              Text(formatClock(Duration(milliseconds: (value * 1000).round())), style: text.labelSmall),
              const Spacer(),
              Text(total > Duration.zero ? formatClock(total) : '--:--', style: text.labelSmall),
            ]),
            const SizedBox(height: 4),
            Row(mainAxisAlignment: MainAxisAlignment.center, children: [
              _SpeedButton(enabled: loaded, speed: state?.speed ?? 1.0, onPick: handler.setSpeed),
              const Spacer(),
              IconButton(
                tooltip: 'Back 15 seconds',
                iconSize: 30,
                onPressed: loaded ? () => handler.skip(-kStorySkip) : null,
                icon: const Icon(Icons.replay_10_rounded),
              ),
              const SizedBox(width: 8),
              SizedBox(
                width: 64,
                height: 64,
                child: FilledButton(
                  style: FilledButton.styleFrom(
                    shape: const CircleBorder(),
                    padding: EdgeInsets.zero,
                    backgroundColor: SpottoColors.accent,
                  ),
                  onPressed: toggle,
                  child: loaded && _busy(state)
                      ? const SizedBox(
                          width: 24, height: 24, child: CircularProgressIndicator(strokeWidth: 2.5, color: Colors.white))
                      : Icon(playing ? Icons.pause_rounded : Icons.play_arrow_rounded, size: 34, semanticLabel: playing ? 'Pause' : 'Play'),
                ),
              ),
              const SizedBox(width: 8),
              IconButton(
                tooltip: 'Forward 15 seconds',
                iconSize: 30,
                onPressed: loaded ? () => handler.skip(kStorySkip) : null,
                icon: const Icon(Icons.forward_10_rounded),
              ),
              const Spacer(),
              const SizedBox(width: 48),
            ]),
            if (item.chapters.isNotEmpty && photos) ...[
              const Divider(height: 24),
              Text('Chapters', style: text.titleSmall),
              const SizedBox(height: 8),
              StoryChapterStrip(item: item, current: chapterIx, onTap: jumpTo),
              const SizedBox(height: 4),
            ],
            if (item.chapters.isNotEmpty && !photos) ...[
              const Divider(height: 24),
              Text('Chapters', style: text.titleSmall),
              const SizedBox(height: 4),
              for (var i = 0; i < item.chapters.length; i++)
                InkWell(
                  borderRadius: BorderRadius.circular(10),
                  onTap: () => jumpTo(i),
                  child: Padding(
                    padding: const EdgeInsets.symmetric(vertical: 9, horizontal: 4),
                    child: Row(children: [
                      Icon(
                        i == chapterIx ? Icons.graphic_eq_rounded : Icons.play_circle_outline_rounded,
                        size: 18,
                        color: i == chapterIx ? SpottoColors.accent : SpottoColors.muted,
                      ),
                      const SizedBox(width: 10),
                      Expanded(
                        child: Text(item.chapters[i].title,
                            style: text.bodyMedium?.copyWith(
                              fontWeight: i == chapterIx ? FontWeight.w700 : FontWeight.w500,
                              color: i == chapterIx ? SpottoColors.accent : SpottoColors.ink,
                            )),
                      ),
                      Text(formatClock(Duration(seconds: item.chapters[i].startSec)),
                          style: text.labelSmall?.copyWith(color: SpottoColors.muted)),
                    ]),
                  ),
                ),
            ],
          ]);
        },
      ),
    );
  }
}

/// Index of the transcript line being heard at [pos]: the last one starting
/// by then, or -1 before the first.
int currentLine(List<TranscriptLine> lines, Duration pos) {
  final sec = pos.inMilliseconds / 1000 + 0.05;
  var lo = 0, hi = lines.length - 1, at = -1;
  while (lo <= hi) {
    final mid = (lo + hi) >> 1;
    if (lines[mid].start <= sec) {
      at = mid;
      lo = mid + 1;
    } else {
      hi = mid - 1;
    }
  }
  return at;
}

/// How many lines a folded transcript shows.
const kTranscriptPeek = 6;

/// The lines a folded transcript of [count] lines shows while line [current]
/// is heard: from the one before it, so it follows along as the audio plays.
(int, int) transcriptWindow(int count, int current) {
  var from = math.max(0, current - 1);
  if (from + kTranscriptPeek > count) from = math.max(0, count - kTranscriptPeek);
  return (from, math.min(count, from + kTranscriptPeek));
}

/// An audio story's transcript under its player: the line being heard is
/// highlighted, and tapping a line plays from there.
class StoryTranscript extends ConsumerStatefulWidget {
  const StoryTranscript({super.key, required this.item, required this.transcript});
  final ContentItem item;
  final ContentTranscript transcript;

  @override
  ConsumerState<StoryTranscript> createState() => _StoryTranscriptState();
}

class _StoryTranscriptState extends ConsumerState<StoryTranscript> {
  bool _open = false;
  // The line being heard, only while this story is loaded. Kept between
  // builds so the subscription isn't restarted on every rebuild.
  Stream<int> _line = const Stream.empty();
  bool? _lineLoaded;

  @override
  Widget build(BuildContext context) {
    final item = widget.item;
    final lines = widget.transcript.lines;
    final handler = ref.watch(audioHandlerProvider);
    final loaded = ref.watch(nowPlayingProvider).value?.id == item.id;
    final state = ref.watch(playbackStateProvider).value;
    final playing = loaded && (state?.playing ?? false) && state?.processingState != AudioProcessingState.completed;
    if (_lineLoaded != loaded) {
      _lineLoaded = loaded;
      _line = loaded ? handler.positionStream.map((p) => currentLine(lines, p)).distinct() : const Stream.empty();
    }

    void playFrom(int i) {
      final to = Duration(milliseconds: (lines[i].start * 1000).round());
      if (loaded) {
        handler.seek(to);
        if (!playing) playStoryAudio(context, ref, item);
      } else {
        playStoryAudio(context, ref, item, start: to);
      }
    }

    return StreamBuilder<int>(
      stream: _line,
      initialData: -1,
      builder: (context, snap) => StoryTranscriptView(
        transcript: widget.transcript,
        chapters: item.chapters,
        current: loaded ? (snap.data ?? -1) : -1,
        open: _open,
        onToggle: () => setState(() => _open = !_open),
        onTapLine: playFrom,
      ),
    );
  }
}

/// The transcript card itself. Long ones are folded to a few lines around
/// the one being heard ([current], -1 for none) until opened.
class StoryTranscriptView extends StatelessWidget {
  const StoryTranscriptView({
    super.key,
    required this.transcript,
    this.chapters = const [],
    required this.current,
    required this.open,
    required this.onToggle,
    required this.onTapLine,
  });
  final ContentTranscript transcript;

  /// The guide's chapters: lines are grouped under the one they're in.
  final List<ContentChapter> chapters;
  final int current;
  final bool open;
  final VoidCallback onToggle;
  final void Function(int index) onTapLine;

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final lines = transcript.lines;
    final folds = lines.length > kTranscriptPeek;
    final (from, to) = open || !folds ? (0, lines.length) : transcriptWindow(lines.length, current);
    int chapterOf(int line) {
      var at = -1;
      for (var c = 0; c < chapters.length; c++) {
        if (chapters[c].startSec <= lines[line].start + 0.05) at = c;
      }
      return at;
    }

    return Container(
      padding: const EdgeInsets.fromLTRB(16, 14, 16, 6),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(20),
        border: Border.all(color: SpottoColors.line, width: 1.5),
      ),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Text('Transcript', style: text.titleSmall),
        const SizedBox(height: 2),
        Text('Tap a line to play from there.', style: text.labelSmall?.copyWith(color: SpottoColors.muted)),
        const SizedBox(height: 6),
        if (from > 0)
          Padding(
            padding: const EdgeInsets.only(left: 4, bottom: 2),
            child: Text('…', style: text.bodyMedium?.copyWith(color: SpottoColors.muted)),
          ),
        for (var i = from; i < to; i++) ...[
          if (chapterOf(i) >= 0 && (i == from || chapterOf(i - 1) != chapterOf(i)))
            _TranscriptChapterHeading(chapter: chapters[chapterOf(i)], number: chapterOf(i) + 1),
          InkWell(
            borderRadius: BorderRadius.circular(10),
            onTap: () => onTapLine(i),
            child: Container(
              padding: const EdgeInsets.symmetric(vertical: 7, horizontal: 4),
              decoration: i == current
                  ? BoxDecoration(color: SpottoColors.accentTint, borderRadius: BorderRadius.circular(10))
                  : null,
              child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
                SizedBox(
                  width: 46,
                  child: Text(
                    formatClock(Duration(milliseconds: (lines[i].start * 1000).round())),
                    style: text.labelSmall?.copyWith(color: i == current ? SpottoColors.accent : SpottoColors.muted),
                  ),
                ),
                Expanded(
                  child: Text(lines[i].text,
                      style: text.bodyMedium?.copyWith(
                        height: 1.4,
                        fontWeight: i == current ? FontWeight.w600 : FontWeight.w400,
                        color: i == current ? SpottoColors.ink : SpottoColors.inkSoft,
                      )),
                ),
              ]),
            ),
          ),
        ],
        if (folds)
          Align(
            alignment: Alignment.centerLeft,
            child: TextButton(
              onPressed: onToggle,
              child: Text(open ? 'Show less' : 'Show full transcript (${lines.length} lines)'),
            ),
          )
        else
          const SizedBox(height: 8),
      ]),
    );
  }
}

/// A chapter's title (with its photo) above its lines in the transcript.
class _TranscriptChapterHeading extends StatelessWidget {
  const _TranscriptChapterHeading({required this.chapter, required this.number});
  final ContentChapter chapter;
  final int number;

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    return Padding(
      padding: const EdgeInsets.fromLTRB(4, 10, 4, 4),
      child: Row(children: [
        if (chapter.imageUrl.isNotEmpty) ...[
          ProgressiveImage(
            url: resolveMediaUrl(chapter.imageUrl),
            width: 40,
            height: 28,
            borderRadius: BorderRadius.circular(6),
          ),
          const SizedBox(width: 8),
        ],
        Expanded(
          child: Text('$number · ${chapter.title}',
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: text.labelLarge?.copyWith(color: SpottoColors.accent, fontWeight: FontWeight.w700)),
        ),
      ]),
    );
  }
}

/// The photo of the chapter playing (the first one before playback), with
/// where it is in the guide. Cross-fades as the guide moves on.
class StoryChapterHero extends StatelessWidget {
  const StoryChapterHero({super.key, required this.item, required this.index});
  final ContentItem item;
  final int index;

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final chapter = item.chapters[index];
    final end = item.chapterEndSec(index);
    final image = item.chapterImage(index);
    final range = formatClock(Duration(seconds: chapter.startSec)) +
        (end > chapter.startSec ? '–${formatClock(Duration(seconds: end))}' : '');
    return ClipRRect(
      borderRadius: BorderRadius.circular(14),
      child: AspectRatio(
        aspectRatio: 16 / 10,
        child: AnimatedSwitcher(
          duration: const Duration(milliseconds: 450),
          child: Stack(key: ValueKey(index), fit: StackFit.expand, children: [
            if (image.isEmpty)
              const ColoredBox(
                color: SpottoColors.accentTint,
                child: Icon(Icons.photo_outlined, color: SpottoColors.accent, size: 40),
              )
            else
              ProgressiveImage(url: resolveMediaUrl(image), width: double.infinity, height: double.infinity),
            const DecoratedBox(
              decoration: BoxDecoration(
                gradient: LinearGradient(
                  begin: Alignment.topCenter,
                  end: Alignment.bottomCenter,
                  stops: [0.45, 1],
                  colors: [Colors.transparent, Color(0xCC000000)],
                ),
              ),
            ),
            Positioned(
              left: 14,
              right: 14,
              bottom: 12,
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
                Text('Chapter ${index + 1} of ${item.chapters.length} · $range',
                    style: text.labelSmall?.copyWith(color: Colors.white70)),
                const SizedBox(height: 2),
                Text(chapter.title,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: text.titleMedium?.copyWith(color: Colors.white, fontWeight: FontWeight.w700)),
              ]),
            ),
          ]),
        ),
      ),
    );
  }
}

/// A guide's chapters as a row of photos: the one playing ([current], -1
/// for none) is highlighted and kept in view; tapping one jumps there.
class StoryChapterStrip extends StatefulWidget {
  const StoryChapterStrip({super.key, required this.item, required this.current, required this.onTap});
  final ContentItem item;
  final int current;
  final void Function(int index) onTap;

  static const cardWidth = 128.0;
  static const gap = 10.0;

  @override
  State<StoryChapterStrip> createState() => _StoryChapterStripState();
}

class _StoryChapterStripState extends State<StoryChapterStrip> {
  final _scroll = ScrollController();

  @override
  void didUpdateWidget(StoryChapterStrip old) {
    super.didUpdateWidget(old);
    if (widget.current != old.current && widget.current >= 0) {
      WidgetsBinding.instance.addPostFrameCallback((_) => _reveal(widget.current));
    }
  }

  void _reveal(int i) {
    if (!_scroll.hasClients) return;
    const step = StoryChapterStrip.cardWidth + StoryChapterStrip.gap;
    final viewport = _scroll.position.viewportDimension;
    final target = (i * step - (viewport - StoryChapterStrip.cardWidth) / 2).clamp(0.0, _scroll.position.maxScrollExtent);
    _scroll.animateTo(target, duration: const Duration(milliseconds: 300), curve: Curves.easeOut);
  }

  @override
  void dispose() {
    _scroll.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final item = widget.item;
    return SizedBox(
      height: 156,
      child: ListView.separated(
        controller: _scroll,
        scrollDirection: Axis.horizontal,
        itemCount: item.chapters.length,
        separatorBuilder: (_, _) => const SizedBox(width: StoryChapterStrip.gap),
        itemBuilder: (context, i) {
          final chapter = item.chapters[i];
          final on = i == widget.current;
          final image = item.chapterImage(i);
          final end = item.chapterEndSec(i);
          return Semantics(
            button: true,
            selected: on,
            label: 'Chapter ${i + 1}: ${chapter.title}',
            child: InkWell(
              borderRadius: BorderRadius.circular(12),
              onTap: () => widget.onTap(i),
              child: Container(
                width: StoryChapterStrip.cardWidth,
                decoration: BoxDecoration(
                  borderRadius: BorderRadius.circular(12),
                  border: Border.all(color: on ? SpottoColors.accent : SpottoColors.line, width: on ? 2 : 1.5),
                ),
                clipBehavior: Clip.antiAlias,
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  SizedBox(
                    height: 76,
                    width: double.infinity,
                    child: Stack(fit: StackFit.expand, children: [
                      if (image.isEmpty)
                        const ColoredBox(color: SpottoColors.accentTint, child: Icon(Icons.photo_outlined, color: SpottoColors.accent))
                      else
                        ProgressiveImage(url: resolveMediaUrl(image), width: double.infinity, height: 76),
                      if (on)
                        const Positioned(
                          right: 6,
                          top: 6,
                          child: CircleAvatar(
                            radius: 12,
                            backgroundColor: SpottoColors.accent,
                            child: Icon(Icons.graphic_eq_rounded, size: 14, color: Colors.white),
                          ),
                        ),
                    ]),
                  ),
                  Padding(
                    padding: const EdgeInsets.fromLTRB(8, 6, 8, 0),
                    child: Text(chapter.title,
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                        style: text.labelMedium?.copyWith(
                          fontWeight: on ? FontWeight.w700 : FontWeight.w600,
                          color: on ? SpottoColors.accent : SpottoColors.ink,
                        )),
                  ),
                  Padding(
                    padding: const EdgeInsets.fromLTRB(8, 2, 8, 0),
                    child: Text(
                      formatClock(Duration(seconds: chapter.startSec)) +
                          (end > chapter.startSec ? '–${formatClock(Duration(seconds: end))}' : ''),
                      style: text.labelSmall?.copyWith(color: SpottoColors.muted),
                    ),
                  ),
                ]),
              ),
            ),
          );
        },
      ),
    );
  }
}

class _SpeedButton extends StatelessWidget {
  const _SpeedButton({required this.enabled, required this.speed, required this.onPick});
  final bool enabled;
  final double speed;
  final Future<void> Function(double) onPick;

  static String _label(double s) => '${s.toStringAsFixed(s == s.roundToDouble() ? 0 : 2).replaceFirst(RegExp(r'0$'), '')}×';

  @override
  Widget build(BuildContext context) {
    return PopupMenuButton<double>(
      enabled: enabled,
      tooltip: 'Playback speed',
      initialValue: speed,
      onSelected: onPick,
      itemBuilder: (context) => [
        for (final s in kStorySpeeds) PopupMenuItem(value: s, child: Text(_label(s))),
      ],
      child: Container(
        width: 48,
        padding: const EdgeInsets.symmetric(vertical: 6),
        decoration: BoxDecoration(
          color: enabled ? SpottoColors.accentTint : SpottoColors.line,
          borderRadius: BorderRadius.circular(999),
        ),
        alignment: Alignment.center,
        child: Text(_label(speed),
            style: Theme.of(context).textTheme.labelMedium?.copyWith(
                  color: enabled ? SpottoColors.accent : SpottoColors.muted,
                )),
      ),
    );
  }
}

/// Shown above the tabs while a story's audio is loaded, except on that
/// story's own page ([location] is the current route).
class StoryMiniPlayer extends ConsumerWidget {
  const StoryMiniPlayer({super.key, required this.location});
  final String location;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final item = ref.watch(nowPlayingProvider).value;
    if (item == null || location == '/story/${Uri.encodeComponent(item.id)}') return const SizedBox.shrink();
    final handler = ref.watch(audioHandlerProvider);
    final state = ref.watch(playbackStateProvider).value;
    final playing = (state?.playing ?? false) && state?.processingState != AudioProcessingState.completed;
    final text = Theme.of(context).textTheme;
    final story = handler.story;

    return Material(
      color: Colors.white,
      child: InkWell(
        onTap: () => context.go('/story/${Uri.encodeComponent(item.id)}'),
        child: Container(
          decoration: const BoxDecoration(border: Border(top: BorderSide(color: SpottoColors.line))),
          child: Column(mainAxisSize: MainAxisSize.min, children: [
            StreamBuilder<Duration>(
              stream: handler.positionStream,
              builder: (context, snap) {
                final total = handler.duration ?? item.duration;
                final pos = snap.data ?? handler.position;
                final v = total == null || total.inMilliseconds == 0 ? 0.0 : pos.inMilliseconds / total.inMilliseconds;
                return LinearProgressIndicator(
                  value: v.clamp(0.0, 1.0),
                  minHeight: 2,
                  backgroundColor: SpottoColors.accentTint,
                  color: SpottoColors.accent,
                );
              },
            ),
            Padding(
              padding: const EdgeInsets.fromLTRB(12, 8, 4, 8),
              child: Row(children: [
                SizedBox(
                  width: 40,
                  height: 40,
                  // The same artwork as the lock screen: the playing chapter's
                  // photo, else the cover.
                  child: item.artUri != null
                      ? ProgressiveImage(url: item.artUri.toString(), borderRadius: BorderRadius.circular(8))
                      : story != null
                          ? StoryCover(item: story, height: 40, borderRadius: BorderRadius.circular(8), iconSize: 20)
                          : const Icon(Icons.headphones_rounded, color: SpottoColors.accent),
                ),
                const SizedBox(width: 12),
                Expanded(
                  child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                    Text(item.title, style: text.titleSmall, maxLines: 1, overflow: TextOverflow.ellipsis),
                    Text(
                      _busy(state) ? 'Loading…' : (playing ? 'Playing' : 'Paused'),
                      style: text.labelSmall?.copyWith(color: SpottoColors.muted),
                    ),
                  ]),
                ),
                IconButton(
                  tooltip: playing ? 'Pause' : 'Play',
                  onPressed: () async {
                    if (playing) return handler.pause();
                    if (state?.processingState == AudioProcessingState.completed) await handler.seek(Duration.zero);
                    await handler.play();
                  },
                  icon: Icon(playing ? Icons.pause_rounded : Icons.play_arrow_rounded, color: SpottoColors.accent),
                ),
                IconButton(
                  tooltip: 'Close player',
                  onPressed: handler.stop,
                  icon: const Icon(Icons.close_rounded, color: SpottoColors.muted),
                ),
              ]),
            ),
          ]),
        ),
      ),
    );
  }
}
