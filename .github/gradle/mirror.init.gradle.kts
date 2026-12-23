// Puts Google's Maven Central mirror first in every build of a CI run,
// including the Flutter SDK's own included Gradle build, whose
// repositories app/android can't change. Without it that build fetches
// straight from repo.maven.apache.org and shared runners get HTTP 429.
val mirror = "https://maven-central.storage-download.googleapis.com/maven2"
gradle.beforeSettings {
    pluginManagement.repositories {
        maven { url = uri(mirror); name = "GoogleMavenCentralMirror" }
        // Declaring any repository drops Gradle's implicit plugin portal,
        // so add back what an unconfigured build would have used.
        google()
        gradlePluginPortal()
    }
    dependencyResolutionManagement.repositories {
        maven { url = uri(mirror); name = "GoogleMavenCentralMirror" }
    }
}
