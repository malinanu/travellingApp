# Releasing Spotto

How a release goes out, in order: check the production environment, bump
the version, build the store files, ship the server, then the apps. The
last section is how to roll back.

What ships where:

| Piece | Built by | Goes to |
|---|---|---|
| API + worker (one image) | `docker-images.yml` on every push to `main` | `ghcr.io/malinanu/travellingapp-api:sha-<commit>` and `:latest`, pulled by the Portainer stack |
| Admin, vendor, website, CMS | `docker-images.yml` | `ghcr.io/malinanu/travellingapp-*` images, same stack |
| Android app | `android-ci.yml` on `main` and manual runs | APK on the `android-testing` pre-release (testers); AAB as an Actions artifact (Play Console) |
| iOS app | `ios-build.yml` on `main` (app changes) and manual runs | unsigned IPA on `ios-testing` (sideload); signed IPA as an Actions artifact (App Store Connect) |

---

## 1. Production environment (Portainer stack env)

The API and the worker now check their own settings at boot. With
`APP_ENV=production` they refuse to start, and log every problem at once,
when a required setting is missing or a test-only one is on
(`server/internal/config/prodcheck.go`). Read the container log in
Portainer if a container keeps restarting after a deploy.

Before the first deploy with this check, open the admin **System health**
page: every item in the "Refuses to start without" column below should
show as configured.

**Refuses to start without** (API and worker unless marked):

| Setting | Why |
|---|---|
| `APP_ENV=production` | Exactly this, lower case. `Production` or a trailing space is refused, because it would quietly skip every production guard. |
| `PUBLIC_API_URL` | `https://…` only. Reset links, PayHere notify URL, email links. |
| `PAYHERE_MERCHANT_ID`, `PAYHERE_MERCHANT_SECRET` | Paid bookings. |
| `PAYHERE_APP_MERCHANT_SECRET` (API) | PayHere signs payments started in the app with the app's own secret; without it those payments are never confirmed. |
| `PAYOUT_ENCRYPTION_KEY` (API) | Vendors can't save payout bank accounts without it (`openssl rand -base64 32`). |
| `R2_ACCOUNT_ID`, `R2_ACCESS_KEY_ID`, `R2_SECRET_ACCESS_KEY`, `R2_BUCKET` | Every photo, video and audio upload; thumbnail and transcript jobs. |
| `FIREBASE_SERVICE_ACCOUNT_JSON` | Push notifications. Use the **production** Firebase project's key (section 4). |
| `TEXTLK_API_TOKEN`, `TEXTLK_SENDER_ID` | SMS codes; production refuses to only log them. |
| `EMAIL_FROM` and either `RESEND_API_KEY` or `SMTP_HOST` + `SMTP_PORT` | Password resets, receipts. `EMAIL_PROVIDER=log` is refused. |

Always required in every environment (checked earlier by `config.Load`):
`DATABASE_URL`, `JWT_SECRET` (16+ characters), `TOTP_ENCRYPTION_KEY`,
`CORS_ORIGINS`.

**Refuses to start with:**

- `FAKE_GATEWAY_SECRET` set (the fake payment page).
- `ENABLE_PPROF` on (`true`, `1`, `yes`, `on`). Leave it out of the stack.

**Warns in the log, still starts** (fix before the investor build):

| Setting | Expected |
|---|---|
| `SENTRY_DSN` | Set, with `SENTRY_ENVIRONMENT=production`. |
| `PAYHERE_SANDBOX` | `false` once live payments start. |
| `PAYPAL_SANDBOX` | `false` if PayPal is on. |
| `CORS_ORIGINS` | Only the `https://` admin and vendor domains. No `*`, `localhost` or `http://`. |
| `REDIS_HOST`, `REDIS_USERNAME`, `REDIS_PASSWORD`, `REDIS_DB` | `redis-central`, `spotto` (the ACL user), its password, `1`. |
| `ADMIN_REQUIRE_2FA` | `true` (the default). |
| `PAYHERE_APP_ID`, `PAYHERE_APP_SECRET` (worker) | Set, or PayHere subscription cancels fail. |

Also check once per release: `ADMIN_EMAIL`/`ADMIN_PASSWORD` set,
`SPOTTO_IMAGE_TAG` empty (= `latest`) unless you are pinning a rollback,
`LOG_MAX_SIZE`/`LOG_MAX_FILE` as you want them.

## 2. Version bump

The app version lives in one place: `version:` in `app/pubspec.yaml`, as
`MAJOR.MINOR.PATCH+BUILD` (for example `1.0.0+12`).

- `MAJOR.MINOR.PATCH` is what stores show (Android `versionName`, iOS
  `CFBundleShortVersionString`).
- `BUILD` must go up for **every** upload to Play Console or App Store
  Connect (Android `versionCode`, iOS `CFBundleVersion`). The stores
  refuse a number they have seen, even from a build you deleted.

Bump it in its own small PR (`chore: release 1.0.0+12`), merge, and use
the CI run of that merge commit for both stores so they ship the same
code. The artifact names carry the version (`spotto-android-1.0.0+12-signed-aab`).

The server has no version number: each image is tagged `sha-<commit>`.
Write the commit you release down, it is the rollback target.

## 3. Store builds from CI

### Android (AAB)

`android-ci.yml` builds `app-release.aab` on `main` and on manual runs
(Actions → Android CI Build → Run workflow). It is signed with the upload
key when these repository secrets exist, otherwise with the debug key and
named `…-debug-signed-aab` (Play refuses it):

| Secret | Value |
|---|---|
| `ANDROID_KEYSTORE_BASE64` | `base64 -w0 upload-keystore.jks` |
| `ANDROID_KEYSTORE_PASSWORD` | keystore password |
| `ANDROID_KEY_ALIAS` | key alias |
| `ANDROID_KEY_PASSWORD` | key password |
| `ANDROID_MAPS_API_KEY` | Maps SDK for Android key (no key = no map tiles) |
| `GOOGLE_SERVER_CLIENT_ID` | already used by the APK build |

Create the upload key once, keep the file and passwords in your password
manager, never in the repo:
`keytool -genkey -v -keystore upload-keystore.jks -keyalg RSA -keysize 2048 -validity 10000 -alias upload`.
With Play App Signing, Google holds the app signing key and this is only
the upload key. The build log prints the AAB's certificate SHA-1/SHA-256:
it must match Play Console → App integrity → Upload key certificate, and
the SHA-1 must be on the Android OAuth client for Google Sign-In.

The artifact also holds `mapping.txt`; upload it in Play Console (App
bundle explorer → the version → Downloads → ReTrace mapping file) so
crash reports are readable. Artifacts are kept 14 days; change it with the
`RELEASE_ARTIFACT_RETENTION_DAYS` repository variable.

### iOS (signed IPA)

`ios-build.yml` has a `build-ios-signed` job that runs on `main` and
manual runs, only when all four signing secrets exist (otherwise it is
skipped and the unsigned build carries on as before). Add them to the
`IOS_MAPS_API_KEY` environment or as repository secrets:

| Secret | Value |
|---|---|
| `IOS_DIST_CERT_P12_BASE64` | Apple Distribution certificate + private key exported from Keychain as .p12, `base64 -i dist.p12` |
| `IOS_DIST_CERT_PASSWORD` | the .p12 export password |
| `IOS_PROVISIONING_PROFILE_BASE64` | App Store profile for `com.spotto.spotto`, base64 |
| `IOS_SHARE_EXTENSION_PROVISIONING_PROFILE_BASE64` | App Store profile for `com.spotto.spotto.ShareExtension`, base64 |
| `IOS_MAPS_API_KEY` | already used; the signed job fails without it rather than ship a blank map |

The team id and profile names are read from the profiles. Both profiles
must include the capabilities in `Runner.entitlements` and
`ShareExtension.entitlements` (App Group, push, Sign in with Apple, and so
on), or the export step fails naming the missing one. The job switches the
two targets to manual signing for that run only; local Xcode keeps
automatic signing.

Upload the IPA from the artifact with Apple's Transporter app (or
`xcrun altool`). It then appears in TestFlight after processing.

## 4. Firebase: separate staging and production projects

Today the app ships the `spotto-demo` Firebase project (committed in
`app/android/app/google-services.json`, `app/ios/Runner/GoogleService-Info.plist`
and `app/lib/firebase_options.dart`). Keep `spotto-demo` as **staging**
and create a **production** project:

1. Firebase console → Add project `spotto-prod`. Add the Android app
   (`com.spotto.spotto`, with the upload key and Play app signing SHA-1/SHA-256)
   and the iOS app (`com.spotto.spotto`, with the APNs key under Cloud
   Messaging).
2. Turn on the same products as staging: Cloud Messaging, Crashlytics.
3. On a release branch run `flutterfire configure --project=spotto-prod`
   in `app/`. It rewrites the three files above; commit them in the
   release PR. Store builds then report to production; keep testing
   builds on staging by not merging that change into feature work, or by
   reverting it after the release.
4. Project settings → Service accounts → Generate new private key on
   `spotto-prod`; paste the JSON as `FIREBASE_SERVICE_ACCOUNT_JSON` in the
   production stack only. Staging keeps the `spotto-demo` key.
5. Restrict both projects' API keys (Google Cloud → Credentials) to their
   app ids and the APIs they use.

A push sent by one project never reaches an app built with the other, so
change the app files and the server key in the same release.

## 5. Store listing

Check before every submission, and fully before the first one.

**Google Play Console**
- Main store listing: name, short and full description, icon 512×512,
  feature graphic 1024×500, at least 2 phone screenshots (plus 7" and 10"
  tablet if listed for tablets).
- App content: privacy policy URL, ads declaration, content rating,
  target audience, Data safety (location, microphone for voice search,
  photos, account data, payments), location permission declaration.
- Release: internal testing first, then production with a staged rollout
  (start at 10–20%).

**App Store Connect**
- App information, privacy policy URL, category, age rating.
- App Privacy answers matching the Play data safety form.
- Screenshots for 6.9" and 6.5" iPhone (and iPad if supported).
- App Review notes with a reviewer login. The public demo logins
  (`*@spotto.dev`) are locked in production, so create a real reviewer
  account first.
- Release with phased release on, so a bad build reaches few people.

## 6. Release steps

1. Everything for the release is merged and CI is green on that commit.
2. Admin → System health: all checks green; backups recent.
3. Take a database backup (pg-backup workflow or the manual steps in
   `server/BACKUP_AND_MIGRATIONS.md`). Migrations run at API boot and
   only go forward.
4. Note the current server tag (`sha-…` of the running image) as the
   rollback target.
5. Portainer → stack → **Pull and redeploy**. Watch the api and worker
   logs for `production check (api): passed` and `production check (worker): passed`,
   then `GET /health` on the public API URL.
6. Smoke test against production: sign in, open Discover and the map,
   search, open a spot, a paid booking in PayHere (sandbox until live),
   a password reset email, a push notification, a photo upload.
7. Bump the app version (section 2), merge, let CI build the AAB and IPA.
8. Install the AAB through Play internal testing and the IPA through
   TestFlight on a real Android phone and a real iPhone. Check the map
   shows tiles and the app talks to the production API.
9. Submit: Play production staged rollout, App Store submission with
   phased release.
10. Watch Crashlytics, Sentry and the admin System health for the first
    day before widening the rollout.

## 7. Rollback

**Server (API, worker, web apps):** in the Portainer stack env set
`SPOTTO_IMAGE_TAG=sha-<previous commit>` and Pull and redeploy. Empty it
again once a fixed build is on `main`. Migrations don't roll back: a new
migration has to keep the previous code working (add columns, don't drop
or rename in the same release; `server/BACKUP_AND_MIGRATIONS.md`). If a
migration itself broke data, restore the backup from section 6, step 3, with the
restore steps in that file.

**Env change that stops the boot:** the log lists what is wrong; fix the
env and redeploy. Do not switch `APP_ENV` away from `production` to get
past it, that turns the fake gateway and demo logins back on.

**Android:** Play Console → Production → the release → **Halt rollout**.
Users who already updated keep it; there is no downgrade. Ship the fix,
or the previous commit, with a higher `BUILD` number and resume.

**iOS:** App Store Connect → the version → **Pause Phased Release**, or
remove the version from sale in an emergency. Ship a fixed build with a
higher `BUILD` number; ask for an expedited review if it's urgent.

**Firebase:** if pushes stop after switching projects, the app files and
`FIREBASE_SERVICE_ACCOUNT_JSON` point at different projects; put the
server key back to the project the installed app uses.
