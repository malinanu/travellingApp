# PayHere SDK (payhere_mobilesdk_flutter), from the SDK's README: R8 in
# release builds otherwise strips the classes it loads by reflection, and
# the card sheet fails only in release.

# Retrofit annotations and interfaces
-keepattributes Signature
-keepattributes *Annotation*

-keep interface retrofit2.** { *; }
-keep class retrofit2.** { *; }
-keep class okhttp3.** { *; }
-keep class okio.** { *; }

# PayHere classes
-keep class lk.payhere.** { *; }
-keep interface lk.payhere.androidsdk.PayhereSDK { *; }
-keep interface u2.c { *; }
-keep class lk.payhere.androidsdk.models.PaymentMethodResponse { *; }
-keep class lk.payhere.androidsdk.models.** { *; }
-keep class lk.payhere.androidsdk.** { *; }

# OkHttp (used by the PayHere SDK) references optional TLS providers that
# aren't on Android's classpath; these are OkHttp's own recommended rules.
-dontwarn org.conscrypt.**
-dontwarn org.bouncycastle.**
-dontwarn org.openjsse.**
-dontwarn okhttp3.internal.platform.**

# shared_preferences_android 2.5.x calls Kotlin suspend functions through JNI
# (package:jni), looking up these Kotlin classes by name. Without these rules
# R8 renames them in release builds (kotlin.coroutines.Continuation became
# "zd.c"), the JNI method lookups fail and the app crashes on launch.
# shared_preferences_android 2.5.2+ and jni 1.1.1+ ship the same rules as
# consumer rules; keep these until both are upgraded.
-keep class kotlin.Unit { *; }
-keep class kotlin.Result { *; }
-keep class kotlin.Result$Failure { *; }
-keep class kotlin.coroutines.Continuation { *; }
-keep class kotlin.coroutines.intrinsics.CoroutineSingletons { *; }
-keep class kotlin.coroutines.intrinsics.IntrinsicsKt { *; }
