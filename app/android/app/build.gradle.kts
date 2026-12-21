import java.util.Properties

plugins {
    id("com.android.application")
    // START: FlutterFire Configuration
    id("com.google.gms.google-services")
    // END: FlutterFire Configuration
    // The Flutter Gradle Plugin must be applied after the Android and Kotlin Gradle plugins.
    id("dev.flutter.flutter-gradle-plugin")
}

// MAPS_API_KEY lives in local.properties (gitignored) so the real key is
// never committed. CI passes it as the MAPS_API_KEY environment variable
// instead (from the ANDROID_MAPS_API_KEY secret). Falls back to an empty
// string if neither is set — the map just won't load tiles until you add it.
val localProperties = Properties()
val localPropertiesFile = rootProject.file("local.properties")
if (localPropertiesFile.exists()) {
    localPropertiesFile.inputStream().use { localProperties.load(it) }
}
val mapsApiKey: String = localProperties.getProperty("MAPS_API_KEY")
    ?: System.getenv("MAPS_API_KEY")?.trim()
    ?: ""

// Release signing comes from android/key.properties (gitignored; CI writes it
// from secrets). A stable key matters: Google Sign-In matches the app by
// package name + signing-key SHA-1, and the debug key CI would otherwise use
// is regenerated on every run. Without key.properties, release falls back to
// the debug key so local `flutter run --release` still works.
// App ID and launcher label come from brand.properties, which
// scripts/rebrand.mjs generates from brand/brand.json.
val brandProperties = Properties()
rootProject.file("brand.properties").inputStream().use { brandProperties.load(it) }

val keyProperties = Properties()
val keyPropertiesFile = rootProject.file("key.properties")
if (keyPropertiesFile.exists()) {
    keyPropertiesFile.inputStream().use { keyProperties.load(it) }
}

android {
    namespace = "com.spotto.spotto"
    // 37 rather than Flutter's default 36: receive_sharing_intent (Share → Spotto)
    // requires it. Only the compile SDK; targetSdk (runtime behaviour) is unchanged.
    compileSdk = maxOf(flutter.compileSdkVersion, 37)
    ndkVersion = flutter.ndkVersion

    buildFeatures {
        // app_name (the launcher label) is a resValue from brand.properties.
        resValues = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
        // flutter_local_notifications (nearby saved-place alerts) needs it.
        isCoreLibraryDesugaringEnabled = true
    }

    defaultConfig {
        // From brand/brand.json (run `node scripts/rebrand.mjs`). The Kotlin
        // namespace above is internal and stays as it is.
        applicationId = brandProperties.getProperty("applicationId")
        resValue("string", "app_name", brandProperties.getProperty("appName"))
        // You can update the following values to match your application needs.
        // For more information, see: https://flutter.dev/to/review-gradle-config.
        // Firebase Android BoM 35 (firebase_core 5.x) needs minSdk 24.
        minSdk = maxOf(flutter.minSdkVersion, 24)
        targetSdk = flutter.targetSdkVersion
        versionCode = flutter.versionCode
        versionName = flutter.versionName
        manifestPlaceholders["MAPS_API_KEY"] = mapsApiKey
    }

    signingConfigs {
        if (keyPropertiesFile.exists()) {
            create("release") {
                storeFile = rootProject.file(keyProperties.getProperty("storeFile"))
                storePassword = keyProperties.getProperty("storePassword")
                keyAlias = keyProperties.getProperty("keyAlias")
                keyPassword = keyProperties.getProperty("keyPassword")
            }
        }
    }

    buildTypes {
        release {
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            signingConfig = if (keyPropertiesFile.exists()) {
                signingConfigs.getByName("release")
            } else {
                signingConfigs.getByName("debug")
            }
        }
    }
}

kotlin {
    compilerOptions {
        jvmTarget = org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17
    }
}

flutter {
    source = "../.."
}

dependencies {
    coreLibraryDesugaring("com.android.tools:desugar_jdk_libs:2.1.4")
}
