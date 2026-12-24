# flutter_tts 4.2.5, patched

This is [flutter_tts 4.2.5](https://pub.dev/packages/flutter_tts/versions/4.2.5) (MIT licence, see `LICENSE`), copied into the repo with one file changed. The app depends on it by path (`app/pubspec.yaml`). Voice search uses it to read its questions aloud.

## Why

Version 4.2.5, the latest release, applies the Kotlin Gradle Plugin itself (`apply plugin: 'kotlin-android'`) and pins AGP 8.13 and Kotlin 2.2.20 in its own `buildscript`. The app builds with AGP 9 and `android.builtInKotlin=true`, which refuses that plugin, so the Android build fails.

## What changed

Only `android/build.gradle`, the same way as `third_party/payhere_mobilesdk_flutter`:

- **Removed** the `buildscript {}` block, the `rootProject.allprojects` repositories, `apply plugin: 'kotlin-android'` and the explicit `kotlin-stdlib` dependency. AGP's built-in Kotlin now compiles the plugin.
- **Replaced** `kotlinOptions { jvmTarget }` with `kotlin { compilerOptions { jvmTarget } }`, and `lintOptions` with `lint`.
- **Removed** the instrumentation test runner and the standalone Gradle wrapper and properties. The example app, tests, changelog and lint config aren't copied.

The Dart, iOS, macOS, Windows and Kotlin sources are unchanged.

## When to remove this copy

Remove it once flutter_tts publishes a release that supports Flutter's built-in Kotlin:

1. Check its `android/build.gradle` doesn't apply `kotlin-android`.
2. Point `app/pubspec.yaml` back at pub.dev.
3. Delete this folder.
