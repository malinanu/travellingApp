# payhere_mobilesdk_flutter 3.2.3, patched

This is PayHere's Flutter plugin, [payhere_mobilesdk_flutter 3.2.3](https://pub.dev/packages/payhere_mobilesdk_flutter/versions/3.2.3) (BSD licence, see `LICENSE`), copied into the repo with one file changed. The app depends on it by path (`app/pubspec.yaml`).

## Why

Version 3.2.3, the latest release, applies the Kotlin Gradle Plugin itself, and pins version 1.8.22 in its own `buildscript`. Because of that:

- Flutter warns that a future release will refuse to build the app.
- The app had to keep `android.builtInKotlin=false`. That mixed Kotlin plugin versions across plugins and broke native_geofence's Kotlin compile on some machines (`Unresolved reference 'NativeGeofenceBackgroundWorker'`).

## What changed

Only `android/build.gradle`:

- **Removed** the `buildscript {}` block (AGP 8.7 and Kotlin 1.8.22 on the classpath) and `apply plugin: "kotlin-android"`. AGP's built-in Kotlin now compiles the plugin.
- **Replaced** `kotlinOptions { jvmTarget }` with `kotlin { compilerOptions { jvmTarget } }`.
- **Removed** `consumerProguardFiles 'proguard-rules.pro'`, and deleted the file. It contained global ProGuard options that AGP 9 rejects in a consumer file. The SDK's keep rules are in `app/android/app/proguard-rules.pro`.
- **Removed** the unit-test setup. The plugin's own tests aren't copied.

The Dart, iOS and Kotlin sources are unchanged.

## When to remove this copy

Remove it once PayHere publishes a release that supports Flutter's built-in Kotlin:

1. Check its `android/build.gradle` doesn't apply `kotlin-android`.
2. Point `app/pubspec.yaml` back at pub.dev.
3. Delete this folder.
