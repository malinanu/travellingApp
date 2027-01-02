// Building blocks for the weather screen: a big "now" header, an hourly card
// with a temperature curve and rain chances, and detail tiles that each carry
// a small picture of their value (UV arc, wind compass, humidity bar, sun arc,
// pressure dial). Drawn with CustomPaint, so no images and no extra packages,
// and the same on iPhone and Android.

import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:intl/intl.dart' show DateFormat;

import '../../../core/theme/palette.dart';
import '../../../data/models/models.dart';

/// Tile and card surface: white with a soft edge, rounded like the sheets.
const _tileRadius = 24.0;
const _rain = Color(0xFF3B82C4);
const _track = Color(0xFFE9E3D6);

class WeatherSurface extends StatelessWidget {
  const WeatherSurface({super.key, required this.child, this.padding = const EdgeInsets.all(16)});
  final Widget child;
  final EdgeInsetsGeometry padding;

  @override
  Widget build(BuildContext context) => Container(
        padding: padding,
        decoration: BoxDecoration(
          color: Colors.white,
          borderRadius: BorderRadius.circular(_tileRadius),
          boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 14, offset: Offset(0, 4))],
        ),
        child: child,
      );
}

/// Large current conditions: temperature, what it's like, feels like, high and low.
class WeatherNowHeader extends StatelessWidget {
  const WeatherNowHeader({super.key, required this.snap, required this.art});
  final WeatherSnapshot snap;
  final Widget art;

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    const white = Colors.white;
    return Row(
      crossAxisAlignment: CrossAxisAlignment.end,
      children: [
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(
              '${snap.now.temp.round()}°',
              key: const Key('weather-now-temp'),
              style: text.displayLarge?.copyWith(
                fontSize: 96,
                height: 1,
                fontWeight: FontWeight.w500,
                color: white,
                letterSpacing: -2,
              ),
            ),
            const SizedBox(height: 6),
            Text(snap.now.conditionLabel,
                style: text.titleLarge?.copyWith(color: white, fontWeight: FontWeight.w700)),
            const SizedBox(height: 2),
            Text('Feels like ${snap.now.feelsLike.round()}°',
                style: text.bodyLarge?.copyWith(color: white.withValues(alpha: 0.85))),
            Text('High ${snap.high.round()}° · Low ${snap.low.round()}°',
                style: text.bodyLarge?.copyWith(color: white.withValues(alpha: 0.85))),
          ]),
        ),
        SizedBox(width: 132, height: 132, child: art),
      ],
    );
  }
}

/// Hourly forecast: times, icons, a smooth temperature curve and rain chance.
class HourlyForecastCard extends StatelessWidget {
  const HourlyForecastCard({super.key, required this.hours, required this.iconFor});
  final List<HourlyPoint> hours;
  final Widget Function(HourlyPoint hour) iconFor;

  static const _colWidth = 56.0;

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final shown = hours.take(24).toList();
    if (shown.isEmpty) return const SizedBox.shrink();
    final temps = shown.map((h) => h.temp).toList();
    final anyRain = shown.any((h) => h.precipProbability > 0);
    return WeatherSurface(
      padding: const EdgeInsets.fromLTRB(0, 16, 0, 12),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: 16),
          child: Text('Hourly forecast', style: text.titleSmall?.copyWith(fontWeight: FontWeight.w800)),
        ),
        const SizedBox(height: 12),
        SizedBox(
          height: anyRain ? 168 : 146,
          child: ListView(
            key: const Key('weather-hourly'),
            scrollDirection: Axis.horizontal,
            padding: const EdgeInsets.symmetric(horizontal: 8),
            children: [
              SizedBox(
                width: _colWidth * shown.length,
                child: Stack(children: [
                  // The curve sits behind the labels, between the icons and the times.
                  Positioned(
                    left: 0,
                    right: 0,
                    top: 66,
                    height: 40,
                    child: CustomPaint(painter: _TempCurvePainter(temps, _colWidth)),
                  ),
                  Row(children: [
                    for (var i = 0; i < shown.length; i++)
                      SizedBox(
                        width: _colWidth,
                        child: Column(children: [
                          Text('${shown[i].temp.round()}°',
                              style: text.titleSmall?.copyWith(fontWeight: FontWeight.w800)),
                          const SizedBox(height: 2),
                          SizedBox(width: 40, height: 40, child: iconFor(shown[i])),
                          const SizedBox(height: 48),
                          if (anyRain)
                            SizedBox(
                              height: 22,
                              child: shown[i].precipProbability > 0
                                  ? Row(mainAxisAlignment: MainAxisAlignment.center, children: [
                                      const Icon(Icons.water_drop_rounded, size: 11, color: _rain),
                                      Text('${shown[i].precipProbability}%',
                                          style: const TextStyle(
                                              fontSize: 11, fontWeight: FontWeight.w700, color: _rain)),
                                    ])
                                  : null,
                            ),
                          Text(
                            i == 0 ? 'Now' : DateFormat('h a').format(shown[i].time),
                            style: text.labelSmall?.copyWith(
                              color: i == 0 ? SpottoColors.ink : SpottoColors.muted,
                              fontWeight: i == 0 ? FontWeight.w800 : FontWeight.w600,
                            ),
                          ),
                        ]),
                      ),
                  ]),
                ]),
              ),
            ],
          ),
        ),
      ]),
    );
  }
}

class _TempCurvePainter extends CustomPainter {
  _TempCurvePainter(this.temps, this.colWidth);
  final List<double> temps;
  final double colWidth;

  @override
  void paint(Canvas canvas, Size size) {
    if (temps.length < 2) return;
    final lo = temps.reduce(math.min), hi = temps.reduce(math.max);
    final span = (hi - lo).abs() < 0.5 ? 1.0 : hi - lo;
    Offset at(int i) => Offset(colWidth * i + colWidth / 2, size.height - 6 - (temps[i] - lo) / span * (size.height - 12));
    final path = Path()..moveTo(at(0).dx, at(0).dy);
    for (var i = 1; i < temps.length; i++) {
      final p0 = at(i - 1), p1 = at(i);
      final mx = (p0.dx + p1.dx) / 2;
      path.cubicTo(mx, p0.dy, mx, p1.dy, p1.dx, p1.dy);
    }
    final fill = Path.from(path)
      ..lineTo(at(temps.length - 1).dx, size.height)
      ..lineTo(at(0).dx, size.height)
      ..close();
    canvas.drawPath(
      fill,
      Paint()
        ..shader = LinearGradient(
          begin: Alignment.topCenter,
          end: Alignment.bottomCenter,
          colors: [SpottoColors.sun.withValues(alpha: 0.28), SpottoColors.sun.withValues(alpha: 0)],
        ).createShader(Offset.zero & size),
    );
    canvas.drawPath(
      path,
      Paint()
        ..color = SpottoColors.sun
        ..style = PaintingStyle.stroke
        ..strokeWidth = 3
        ..strokeCap = StrokeCap.round,
    );
    canvas.drawCircle(at(0), 5, Paint()..color = SpottoColors.sun);
    canvas.drawCircle(at(0), 2.5, Paint()..color = Colors.white);
  }

  @override
  bool shouldRepaint(_TempCurvePainter old) => old.temps != temps;
}

/// One square detail tile: a label with its icon, the value, a small
/// picture and a line that says what the value means.
class WeatherDetailTile extends StatelessWidget {
  const WeatherDetailTile({
    super.key,
    required this.icon,
    required this.label,
    required this.value,
    required this.note,
    required this.visual,
  });

  final IconData icon;
  final String label;
  final String value;
  final String note;
  final Widget visual;

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    return Semantics(
      label: '$label $value. $note',
      excludeSemantics: true,
      child: WeatherSurface(
        padding: const EdgeInsets.all(14),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Row(children: [
            Icon(icon, size: 16, color: SpottoColors.muted),
            const SizedBox(width: 6),
            Expanded(
              child: Text(label,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: text.labelMedium?.copyWith(color: SpottoColors.muted, fontWeight: FontWeight.w700)),
            ),
          ]),
          const SizedBox(height: 6),
          Text(value,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: text.titleLarge?.copyWith(fontWeight: FontWeight.w800, color: SpottoColors.ink)),
          Expanded(child: Center(child: visual)),
          Text(note,
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
        ]),
      ),
    );
  }
}

/// The grid of detail tiles for one weather snapshot.
class WeatherDetailsGrid extends StatelessWidget {
  const WeatherDetailsGrid({super.key, required this.snap, this.now});
  final WeatherSnapshot snap;
  final DateTime? now;

  @override
  Widget build(BuildContext context) {
    final n = snap.now;
    final t = now ?? DateTime.now();
    final fmt = DateFormat('h:mm a');
    final daytime = !t.isBefore(snap.sunrise) && !t.isAfter(snap.sunset);
    final tiles = <Widget>[
      WeatherDetailTile(
        key: const Key('weather-tile-uv'),
        icon: Icons.wb_sunny_outlined,
        label: 'UV index',
        value: n.uvIndex.toStringAsFixed(0),
        note: uvLabel(n.uvIndex),
        visual: _Gauge(fraction: (n.uvIndex / 11).clamp(0.0, 1.0), colors: const [
          Color(0xFF4CAF50),
          Color(0xFFFFC107),
          Color(0xFFFF7043),
          Color(0xFFE53935),
          Color(0xFF8E24AA),
        ]),
      ),
      WeatherDetailTile(
        key: const Key('weather-tile-wind'),
        icon: Icons.air_rounded,
        label: 'Wind',
        value: '${n.windSpeed.round()} km/h',
        note: 'From the ${compassPoint(n.windDirection)}',
        visual: _Compass(degrees: n.windDirection.toDouble()),
      ),
      WeatherDetailTile(
        key: const Key('weather-tile-humidity'),
        icon: Icons.water_drop_outlined,
        label: 'Humidity',
        value: '${n.humidity}%',
        note: humidityLabel(n.humidity),
        visual: _Bar(fraction: n.humidity / 100, color: _rain),
      ),
      WeatherDetailTile(
        key: const Key('weather-tile-rain'),
        icon: Icons.umbrella_outlined,
        label: 'Chance of rain',
        value: '${n.precipProbability}%',
        note: n.precipProbability >= 60
            ? 'Take an umbrella'
            : n.precipProbability >= 30
                ? 'A shower is possible'
                : 'Rain is unlikely',
        visual: _Bar(fraction: n.precipProbability / 100, color: _rain),
      ),
      WeatherDetailTile(
        key: const Key('weather-tile-sun'),
        icon: Icons.wb_twilight_rounded,
        label: daytime ? 'Sunset' : 'Sunrise',
        value: daytime ? fmt.format(snap.sunset) : fmt.format(snap.sunrise),
        note: daytime ? 'Sunrise ${fmt.format(snap.sunrise)}' : 'Sunset ${fmt.format(snap.sunset)}',
        visual: _SunArc(fraction: sunProgress(snap.sunrise, snap.sunset, t)),
      ),
      WeatherDetailTile(
        key: const Key('weather-tile-pressure'),
        icon: Icons.speed_rounded,
        label: 'Pressure',
        value: '${n.pressure.round()} hPa',
        note: n.pressure < 1005
            ? 'Low, unsettled weather likely'
            : n.pressure > 1020
                ? 'High, settled weather'
                : 'Normal',
        visual: _Gauge(fraction: ((n.pressure - 980) / 60).clamp(0.0, 1.0), colors: const [SpottoColors.accent]),
      ),
      WeatherDetailTile(
        key: const Key('weather-tile-visibility'),
        icon: Icons.visibility_outlined,
        label: 'Visibility',
        value: '${n.visibility.round()} km',
        note: n.visibility >= 10 ? 'Clear view' : (n.visibility >= 4 ? 'A little hazy' : 'Poor, take care on the road'),
        visual: _Bar(fraction: (n.visibility / 20).clamp(0.0, 1.0), color: SpottoColors.accent),
      ),
      WeatherDetailTile(
        key: const Key('weather-tile-cloud'),
        icon: Icons.cloud_outlined,
        label: 'Cloud cover',
        value: '${n.cloudCover}%',
        note: n.cloudCover >= 75 ? 'Mostly cloudy' : (n.cloudCover >= 30 ? 'Some clouds' : 'Mostly clear'),
        visual: _Bar(fraction: n.cloudCover / 100, color: SpottoColors.muted),
      ),
    ];
    return LayoutBuilder(builder: (context, c) {
      final cols = c.maxWidth >= 640 ? 4 : 2;
      return GridView.count(
        key: const Key('weather-details'),
        crossAxisCount: cols,
        shrinkWrap: true,
        physics: const NeverScrollableScrollPhysics(),
        mainAxisSpacing: 12,
        crossAxisSpacing: 12,
        // Square-ish, with room for text at the largest phone text size.
        childAspectRatio: MediaQuery.textScalerOf(context).scale(1) > 1.2 ? 0.78 : 0.95,
        children: tiles,
      );
    });
  }
}

String uvLabel(double uv) {
  if (uv < 3) return 'Low';
  if (uv < 6) return 'Moderate, use sunscreen';
  if (uv < 8) return 'High, cover up at midday';
  if (uv < 11) return 'Very high, find shade';
  return 'Extreme, stay out of the sun';
}

String humidityLabel(int h) {
  if (h >= 80) return 'Very humid, feels sticky';
  if (h >= 60) return 'Humid';
  if (h >= 35) return 'Comfortable';
  return 'Dry';
}

String compassPoint(int degrees) {
  const points = ['north', 'northeast', 'east', 'southeast', 'south', 'southwest', 'west', 'northwest'];
  return points[((degrees % 360) / 45).round() % 8];
}

/// 0 at sunrise, 1 at sunset, clamped outside daylight.
double sunProgress(DateTime sunrise, DateTime sunset, DateTime now) {
  final day = sunset.difference(sunrise).inSeconds;
  if (day <= 0) return 0;
  return (now.difference(sunrise).inSeconds / day).clamp(0.0, 1.0);
}

class _Gauge extends StatelessWidget {
  const _Gauge({required this.fraction, required this.colors});
  final double fraction;
  final List<Color> colors;

  @override
  Widget build(BuildContext context) =>
      SizedBox(width: 92, height: 50, child: CustomPaint(painter: _GaugePainter(fraction, colors)));
}

class _GaugePainter extends CustomPainter {
  _GaugePainter(this.fraction, this.colors);
  final double fraction;
  final List<Color> colors;

  @override
  void paint(Canvas canvas, Size size) {
    const stroke = 8.0;
    final r = math.min(size.width / 2, size.height) - stroke / 2;
    final center = Offset(size.width / 2, size.height - stroke / 2);
    final rect = Rect.fromCircle(center: center, radius: r);
    canvas.drawArc(rect, math.pi, math.pi, false,
        Paint()
          ..color = _track
          ..style = PaintingStyle.stroke
          ..strokeWidth = stroke
          ..strokeCap = StrokeCap.round);
    final paint = Paint()
      ..style = PaintingStyle.stroke
      ..strokeWidth = stroke
      ..strokeCap = StrokeCap.round;
    if (colors.length == 1) {
      paint.color = colors.first;
    } else {
      paint.shader = SweepGradient(startAngle: math.pi, endAngle: 2 * math.pi, colors: colors).createShader(rect);
    }
    canvas.drawArc(rect, math.pi, math.pi * fraction.clamp(0.02, 1.0), false, paint);
    final a = math.pi + math.pi * fraction;
    final dot = center + Offset(math.cos(a), math.sin(a)) * r;
    canvas.drawCircle(dot, 6, Paint()..color = Colors.white);
    canvas.drawCircle(dot, 6, Paint()..color = SpottoColors.ink..style = PaintingStyle.stroke..strokeWidth = 2);
  }

  @override
  bool shouldRepaint(_GaugePainter old) => old.fraction != fraction;
}

class _Bar extends StatelessWidget {
  const _Bar({required this.fraction, required this.color});
  final double fraction;
  final Color color;

  @override
  Widget build(BuildContext context) => ClipRRect(
        borderRadius: BorderRadius.circular(6),
        child: SizedBox(
          height: 12,
          child: Stack(children: [
            const Positioned.fill(child: ColoredBox(color: _track)),
            Positioned.fill(
              child: Align(
                alignment: AlignmentDirectional.centerStart,
                child: FractionallySizedBox(
                  widthFactor: fraction.clamp(0.0, 1.0),
                  heightFactor: 1,
                  child: ColoredBox(color: color),
                ),
              ),
            ),
          ]),
        ),
      );
}

class _Compass extends StatelessWidget {
  const _Compass({required this.degrees});
  final double degrees;

  @override
  Widget build(BuildContext context) => SizedBox(
        width: 62,
        height: 62,
        child: Stack(alignment: Alignment.topCenter, children: [
          Positioned.fill(child: CustomPaint(painter: _CompassPainter(degrees))),
          const Padding(
            padding: EdgeInsets.only(top: 3),
            child: Text('N', style: TextStyle(fontSize: 10, height: 1, fontWeight: FontWeight.w800, color: SpottoColors.muted)),
          ),
        ]),
      );
}

class _CompassPainter extends CustomPainter {
  _CompassPainter(this.degrees);
  final double degrees;

  @override
  void paint(Canvas canvas, Size size) {
    final c = size.center(Offset.zero);
    final r = size.shortestSide / 2 - 2;
    canvas.drawCircle(c, r, Paint()..color = _track..style = PaintingStyle.stroke..strokeWidth = 2);
    // The wind comes FROM `degrees`, so the arrow points the way it blows.
    canvas.save();
    canvas.translate(c.dx, c.dy);
    canvas.rotate((degrees + 180) * math.pi / 180);
    final arrow = Path()
      ..moveTo(0, -r + 12)
      ..lineTo(7, -r + 24)
      ..lineTo(2, -r + 22)
      ..lineTo(2, r - 12)
      ..lineTo(-2, r - 12)
      ..lineTo(-2, -r + 22)
      ..lineTo(-7, -r + 24)
      ..close();
    canvas.drawPath(arrow, Paint()..color = SpottoColors.accent);
    canvas.restore();
  }

  @override
  bool shouldRepaint(_CompassPainter old) => old.degrees != degrees;
}

class _SunArc extends StatelessWidget {
  const _SunArc({required this.fraction});
  final double fraction;

  @override
  Widget build(BuildContext context) =>
      SizedBox(width: 100, height: 50, child: CustomPaint(painter: _SunArcPainter(fraction)));
}

class _SunArcPainter extends CustomPainter {
  _SunArcPainter(this.fraction);
  final double fraction;

  @override
  void paint(Canvas canvas, Size size) {
    final base = size.height - 4;
    final r = math.min(size.width / 2 - 6, base - 4);
    final c = Offset(size.width / 2, base);
    canvas.drawLine(Offset(0, base), Offset(size.width, base), Paint()..color = _track..strokeWidth = 2);
    final rect = Rect.fromCircle(center: c, radius: r);
    final dashed = Paint()
      ..color = _track
      ..style = PaintingStyle.stroke
      ..strokeWidth = 2;
    for (var a = 0.0; a < math.pi; a += math.pi / 18) {
      canvas.drawArc(rect, math.pi + a, math.pi / 36, false, dashed);
    }
    canvas.drawArc(rect, math.pi, math.pi * fraction, false,
        Paint()
          ..color = SpottoColors.sun
          ..style = PaintingStyle.stroke
          ..strokeWidth = 3
          ..strokeCap = StrokeCap.round);
    final a = math.pi + math.pi * fraction;
    final sun = c + Offset(math.cos(a), math.sin(a)) * r;
    canvas.drawCircle(sun, 7, Paint()..color = SpottoColors.sun);
  }

  @override
  bool shouldRepaint(_SunArcPainter old) => old.fraction != fraction;
}
