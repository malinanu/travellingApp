allprojects {
    repositories {
        google()
        // Google's Maven Central mirror avoids 429 rate-limits on shared CI runners.
        maven("https://maven-central.storage-download.googleapis.com/maven2")
        mavenCentral()
        // The PayHere Android SDK behind payhere_mobilesdk_flutter.
        maven("https://jitpack.io")
    }
}

val newBuildDir: Directory =
    rootProject.layout.buildDirectory
        .dir("../../build")
        .get()
rootProject.layout.buildDirectory.value(newBuildDir)

subprojects {
    val newSubprojectBuildDir: Directory = newBuildDir.dir(project.name)
    project.layout.buildDirectory.value(newSubprojectBuildDir)
}
// The PayHere plugin's consumer ProGuard file breaks AGP 9 release builds;
// see payhere-consumer-rules-fix.gradle.
subprojects {
    if (name == "payhere_mobilesdk_flutter") {
        val fix = { apply(from = rootProject.file("payhere-consumer-rules-fix.gradle")) }
        if (state.executed) fix() else afterEvaluate { fix() }
    }
}
subprojects {
    project.evaluationDependsOn(":app")
}

tasks.register<Delete>("clean") {
    delete(rootProject.layout.buildDirectory)
}
