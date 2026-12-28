# Shipping the apps to the App Store and Google Play

`.github/workflows/mobile-release.yml` builds the store versions of the app
and uploads them for you:

| Platform | Builds | Uploads to |
|---|---|---|
| iOS | signed IPA (Sign in with Apple on) | App Store Connect, shows up in TestFlight |
| Android | signed AAB (Play needs AAB, not APK) | Google Play, **internal testing** track |

## When it runs

- **Every merge to `main` that changes `app/`.** Both stores get a new test
  build. To stop that and ship only on tags and manual runs, add the
  repository variable `RELEASE_ON_MERGE` = `false`.
- **A pushed tag `v*`**, for example `git tag v1.0.0 && git push origin v1.0.0`.
- **By hand:** Actions → *Mobile release (TestFlight + Google Play)* → Run
  workflow. Here you can pick:
  - iOS and/or Android,
  - **Submit to App Store review** (off by default),
  - the Play track: `internal` (default), `alpha` (closed), `beta` (open) or
    `production`, and for production the share of users for the staged
    rollout (default 0.1 = 10%).

Automatic runs only reach testers. Nothing goes to App Store review or the
Play production track unless you start a manual run with that option.

Until a platform's secrets are all set, its job is skipped and the run's
summary page lists which secrets are missing. So it's safe to merge this
before the accounts are ready.

**Build numbers.** Both stores get the same build number:
`run number of this workflow + MOBILE_BUILD_NUMBER_OFFSET` (default 100).
The version shown in the stores (for example `0.1.0`) still comes from
`version:` in `app/pubspec.yaml`; raise it there for a new public version.
A store refuses a build number it has already seen, so if you ever upload a
build by hand with a higher number, raise the `MOBILE_BUILD_NUMBER_OFFSET`
variable above it.

Every run also keeps the IPA and the AAB (+ `mapping.txt`) as Actions
artifacts for 14 days.

Where to add secrets: GitHub → repo → Settings → Secrets and variables →
Actions. iOS secrets can go in the `IOS_MAPS_API_KEY` environment (where
the Maps key already is) or as repository secrets; Android secrets go in
repository secrets.

---

## Part 1: iOS, one-time setup

You need a Mac with Xcode for steps 4 and 5 only (making the certificate).
Everything else is in the browser.

### 1. App IDs with Sign in with Apple

[developer.apple.com](https://developer.apple.com/account) → Certificates,
IDs & Profiles → Identifiers → **+** → App IDs → App.

1. **App:** Bundle ID (explicit) `com.spotto.spotto`. Capabilities: tick
   **Sign in with Apple** (primary App ID), **App Groups**, **Push
   Notifications**. Save.
2. **Share Extension:** Bundle ID `com.spotto.spotto.ShareExtension`.
   Capabilities: **App Groups**. Save.
3. Identifiers → filter **App Groups** → **+** → `group.com.spotto.spotto`.
   Then open each of the two App IDs above → App Groups → Configure → tick
   that group → Save.

Sign in with Apple on the iPhone needs nothing else on the server: the app's
token is issued for `com.spotto.spotto`, which is the server's default
`APPLE_BUNDLE_ID`. A Services ID and a key are only needed for Sign in with
Apple on a website or on Android, which Spotto doesn't use.

### 2. The app record in App Store Connect

[appstoreconnect.apple.com](https://appstoreconnect.apple.com) → Apps →
**+** → New App: platform iOS, name Spotto, primary language, bundle ID
`com.spotto.spotto`, SKU (anything, for example `spotto-ios`), User Access:
Full Access.

### 3. App Store Connect API key (lets GitHub upload)

App Store Connect → Users and Access → **Integrations** → App Store Connect
API → Team Keys → **+**. Name it `GitHub Actions`, access **App Manager**.

- Copy the **Issuer ID** (top of the page) → secret `APP_STORE_CONNECT_ISSUER_ID`.
- Copy the **Key ID** of the new key → secret `APP_STORE_CONNECT_KEY_ID`.
- **Download API Key** (`AuthKey_XXXX.p8`, you can download it only once).
  Open it in a text editor and paste the whole text, including the
  `-----BEGIN PRIVATE KEY-----` lines → secret `APP_STORE_CONNECT_PRIVATE_KEY`.

### 4. Distribution certificate

On the Mac: Keychain Access → Certificate Assistant → **Request a
Certificate From a Certificate Authority** → your email, "Saved to disk".

developer.apple.com → Certificates → **+** → **Apple Distribution** →
upload that request → download the `.cer` and double-click it.

Keychain Access → My Certificates → right-click *Apple Distribution: …* →
Export → `.p12`, choose a password. Then in Terminal:

```
base64 -i dist.p12 | pbcopy
```

- Paste → secret `IOS_DIST_CERT_P12_BASE64`.
- The export password → secret `IOS_DIST_CERT_PASSWORD`.

Keep the `.p12` and its password in your password manager. The
certificate lasts a year; when it expires, repeat this step and the next
one.

### 5. App Store provisioning profiles (two of them)

developer.apple.com → Profiles → **+** → Distribution → **App Store
Connect** →

1. App ID `com.spotto.spotto` → the certificate from step 4 → name
   `Spotto App Store` → Generate → Download.
2. Again for `com.spotto.spotto.ShareExtension` → name
   `Spotto Share Extension App Store` → Download.

```
base64 -i Spotto_App_Store.mobileprovision | pbcopy
```

- App profile → secret `IOS_PROVISIONING_PROFILE_BASE64`.
- Share Extension profile → secret `IOS_SHARE_EXTENSION_PROVISIONING_PROFILE_BASE64`.

If you change a capability on an App ID later, make the profile again and
replace the secret. The workflow stops with a clear error if the app
profile has no Sign in with Apple.

### 6. Secrets and variables, iOS

| Name | Kind | What |
|---|---|---|
| `APP_STORE_CONNECT_ISSUER_ID` | secret | step 3 |
| `APP_STORE_CONNECT_KEY_ID` | secret | step 3 |
| `APP_STORE_CONNECT_PRIVATE_KEY` | secret | step 3, the `.p8` text |
| `IOS_DIST_CERT_P12_BASE64` | secret | step 4 |
| `IOS_DIST_CERT_PASSWORD` | secret | step 4 |
| `IOS_PROVISIONING_PROFILE_BASE64` | secret | step 5 |
| `IOS_SHARE_EXTENSION_PROVISIONING_PROFILE_BASE64` | secret | step 5 |
| `IOS_MAPS_API_KEY` | secret | already set |
| `GOOGLE_SERVER_CLIENT_ID` | secret | already set |
| `APPLE_TEAM_ID` | variable, optional | your 10-character Team ID; the run checks the profiles belong to it |
| `IOS_BUNDLE_ID` | variable, optional | only if the bundle ID ever changes (default `com.spotto.spotto`) |
| `IOS_USES_NON_EXEMPT_ENCRYPTION` | variable, optional | see step 7 |

Also add the iOS bundle ID `com.spotto.spotto` to the iOS Maps key's
restrictions in Google Cloud if it isn't there yet, or the map is blank.

### 7. First TestFlight build

1. Run the workflow by hand (iOS only is fine). It takes 20 to 40 minutes,
   longer if GitHub's Macs are busy.
2. App Store Connect → the app → **TestFlight**. The build shows as
   *Processing*, then *Ready to Submit* or *Missing Compliance*.
3. **Missing Compliance:** Apple asks whether the app uses encryption beyond
   standard HTTPS. Answer it for this build. If your answer is "only
   standard encryption", you can add the repository variable
   `IOS_USES_NON_EXEMPT_ENCRYPTION` = `false` and later builds answer it by
   themselves (`true` if the app does use other encryption). This is your
   declaration to Apple, so set it only if it's true.
4. TestFlight → Internal Testing → **+** → make a group, add yourself (and
   testers with an App Store Connect role). Install **TestFlight** on the
   iPhone and open the invite.
5. Check on a real iPhone: the map has tiles, **Sign in with Apple** shows
   and works, push notifications arrive, the app talks to the production API.

### 8. Before the first App Store review

App Store Connect → the app:

- **App Information:** category, age rating, privacy policy URL.
- **App Privacy:** answer the data questions (location, microphone for
  voice search, photos, account data, payments, crash data). Keep them in
  line with the Play data safety form.
- **The version page (iOS App 0.1.0):** screenshots for 6.9" and 6.5"
  iPhone, description, keywords, support URL.
- **App Review Information:** a reviewer login. The demo logins
  (`*@spotto.dev`) are locked in production, so make a real reviewer
  account first. Add notes for anything a reviewer can't reach on their own.

### 9. Sending a build to review

Either:

- **From GitHub:** Run workflow → tick **Submit to App Store review**. It
  uploads, waits for Apple to process the build, then submits that build
  for the version in `pubspec.yaml`, with phased release on and release
  after approval left to you (it never releases by itself). The listing
  from step 8 must already be complete, or Apple refuses the submission.
- **By hand:** App Store Connect → the version page → Build → pick a
  TestFlight build → **Add for Review** → Submit.

After approval, press **Release This Version** in App Store Connect.

---

## Part 2: Android, one-time setup

### 1. Upload key (keystore)

If the `ANDROID_KEYSTORE_*` secrets are already set (the Android CI build
uses them), skip to step 2 and use that same key. Otherwise, once:

```
keytool -genkey -v -keystore upload-keystore.jks -keyalg RSA -keysize 2048 -validity 10000 -alias upload
base64 -w0 upload-keystore.jks
```

| Secret | Value |
|---|---|
| `ANDROID_KEYSTORE_BASE64` | the base64 output |
| `ANDROID_KEYSTORE_PASSWORD` | keystore password |
| `ANDROID_KEY_ALIAS` | `upload` |
| `ANDROID_KEY_PASSWORD` | key password |

Keep the `.jks` and passwords in your password manager. Lose it and you
have to ask Google to reset the upload key.

### 2. The app in Play Console

[play.google.com/console](https://play.google.com/console) → Create app:
name Spotto, app, free, accept the declarations (yours to read).

### 3. Play App Signing and the first upload (by hand, once)

Google's API can't create the app's first release, so the first AAB goes
up by hand:

1. Actions → *Android CI Build* → the latest run on `main` → download
   `spotto-android-…-signed-aab` (it must say `signed`, not
   `debug-signed`).
2. Play Console → the app → Testing → **Internal testing** → Create new
   release. Accept **Play App Signing** when asked (Google keeps the app
   signing key, your keystore is the upload key). Upload the AAB, save,
   review, roll out to internal testing.
3. Add testers: Internal testing → Testers → an email list with your
   address → copy the opt-in link and open it on the phone.
4. Play Console → Test and release → **App integrity** → copy the **App
   signing** SHA-1 and add it to the Android OAuth client in Google Cloud
   (and to Firebase), or Google Sign-In fails on Play installs. Also add it
   to the Android Maps key's restrictions with package `com.spotto.spotto`.

That manual upload has build number 1, which is why the workflow starts at
101.

### 4. Service account that lets GitHub upload

1. [console.cloud.google.com](https://console.cloud.google.com), the same
   project as the app's other keys → IAM & Admin → Service Accounts →
   Create → name `github-play-upload` → no roles → Done.
2. Open it → Keys → Add key → JSON → download.
3. Enable the **Google Play Android Developer API** for that project (APIs
   & Services → Library).
4. Play Console → **Users and permissions** → Invite new users → the
   service account's email → App permissions: Spotto → tick *Release apps
   to testing tracks*, *View app information* and, if you want production
   from GitHub, *Release to production*. Invite.
5. Paste the whole JSON file's text → secret `PLAY_SERVICE_ACCOUNT_JSON`.

Access can take up to a day to start working the first time.

### 5. Secrets and variables, Android

| Name | Kind | What |
|---|---|---|
| `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD` | secret | step 1 |
| `PLAY_SERVICE_ACCOUNT_JSON` | secret | step 4 |
| `ANDROID_MAPS_API_KEY` | secret | Maps SDK for Android key; the job won't start without it, so a store build never has a blank map |
| `GOOGLE_SERVER_CLIENT_ID` | secret | already set |
| `PLAY_RELEASE_STATUS` | variable | set to `draft` until the app's first release has passed Google's review (Play only accepts draft releases from the API before that). Then delete it, and uploads go straight to testers. |
| `ANDROID_PACKAGE_NAME` | variable, optional | only if the package name ever changes (default `com.spotto.spotto`) |

While `PLAY_RELEASE_STATUS` is `draft`, each upload waits in Play Console
→ Internal testing as a draft; press Review release → Start rollout there.

### 6. Before the first production release

Play Console → **App content**: privacy policy, ads, content rating,
target audience, **Data safety** (location, microphone for voice search,
app interactions, photos, account data, payments), the location
permission declaration. **Main store listing**: short and full
description, icon 512×512, feature graphic 1024×500, phone screenshots.

New personal developer accounts must run a closed test (at least 12
testers for 14 days) before production is unlocked; Play Console shows
this under the Dashboard if it applies to your account.

### 7. Going to production

Run workflow → Android → track `production`, rollout `0.1` (10% of users).
Widen it in Play Console → Production → **Increase rollout**, or halt it
there if something's wrong. Google reviews production releases, usually
within a few days for a new app.

---

## Other optional variables

| Variable | Default | What |
|---|---|---|
| `RELEASE_ON_MERGE` | on | `false` = only tags and manual runs ship |
| `MOBILE_BUILD_NUMBER_OFFSET` | `100` | added to the run number for the build number |
| `RELEASE_API_URL` | app default (production API) | point a store build at another API |
| `RELEASE_ARTIFACT_RETENTION_DAYS` | `14` | how long the IPA/AAB artifacts are kept |

## When a run fails

- **iOS "profile is for …, expected …" or "no Sign in with Apple":** the
  profile is for the wrong App ID or was made before the capability was
  ticked. Make it again (part 1, step 5).
- **iOS export fails naming an entitlement:** the profile is missing that
  capability; tick it on the App ID and make the profile again.
- **iOS upload "bundle version must be higher":** raise
  `MOBILE_BUILD_NUMBER_OFFSET`.
- **iOS job waits a long time to start:** GitHub's Macs are busy; it isn't
  failing. Set `RELEASE_ON_MERGE=false` if merges come faster than builds.
- **Play "Only releases with status draft may be created on draft app":**
  set `PLAY_RELEASE_STATUS=draft` (part 2, step 5).
- **Play "The caller does not have permission":** the service account's
  invite in Play Console is missing a permission, or is less than a day
  old.
- **Play "APK specifies a version code that has already been used":**
  raise `MOBILE_BUILD_NUMBER_OFFSET`.
