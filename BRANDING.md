# Branding: changing the product name

The product name, app IDs, contact emails, public domain and icons all come from
one folder, `brand/`. One command applies them everywhere.

## Change the name

```bash
node scripts/rebrand.mjs --name "Wanderly" --app-name "Wanderly" --domain wanderly.app \
  --hello-email hello@wanderly.app --support-email support@wanderly.app --partners-email partners@wanderly.app
```

Or edit `brand/brand.json` by hand and run `node scripts/rebrand.mjs`. Commit everything it changes.

| Field | Used for |
|---|---|
| `name` | Every user-facing mention: app screens and translations, emails, SMS, checkout pages, both portals, the website |
| `appName` | Label under the app icon (keep it to 12 characters or fewer) |
| `tagline` | Email footer |
| `androidApplicationId`, `iosBundleId` | Store identity; `--app-id` sets both |
| `domain` | Share links (`<domain>/t/…`, `<domain>/g/…`) |
| `helloEmail`, `supportEmail`, `partnersEmail` | Contact addresses shown to users and vendors |
| `iconBackground` | Android adaptive icon background |

## Change the icon

1. Replace the images in `brand/`:
   - `app-icon.png`: 1024×1024, no transparency (iOS + older Android)
   - `app-icon-foreground.png`: 432×432 with transparency; keep the art inside the middle two-thirds (Android adaptive icon)
   - `icon.svg`: favicon for both portals and the website
   - `apple-icon.png`: 180×180, the portals' home-screen icon
2. Run `node scripts/rebrand.mjs`. It regenerates the launcher icons with `flutter_launcher_icons`, so Flutter must be on your PATH. If it isn't, set `FLUTTER=/path/to/flutter/bin/flutter`.

The colour theme is separate and doesn't change.

## What is generated

Never edit these by hand; CI runs `node scripts/rebrand.mjs --check` and fails if they're stale.

- `app/lib/core/brand.g.dart`: `kBrandName`, `kBrandDomain`, `kBrandHelloEmail`, …
- `app/android/brand.properties`: Android `applicationId` and launcher label
- `app/ios/Flutter/Brand.xcconfig`: `$(BRAND_NAME)` / `$(BRAND_APP_NAME)`, used by `Info.plist`
- `app/ios/Runner.xcodeproj/project.pbxproj`: the bundle ID lines
- `app/flutter_launcher_icons.yaml`
- `server/internal/brand/brand.go`: `brand.Name`, `brand.Domain`, …
- `web/packages/shared/src/brand.ts`: `BRAND_NAME`, … (import from `@spotto/shared/brand` in server components)
- Website HTML/JS/CSS, CMS admin title and seed, `.env.example` `EMAIL_FROM`, and CI bundle IDs: the previous values are swapped for the new ones, using `brand/.applied.json`
- Portal and website icons, copied from `brand/`

The same check fails if new code hard-codes the product name in a user-facing string. Use the constant instead:
- Dart: `'Welcome to $kBrandName'`
- Go: `"Welcome to " + brand.Name`
- TS: `` `Welcome to ${BRAND_NAME}` ``

## Deliberately not renamed

These are internal names that users never see:
- the Dart package `spotto`
- the Go module `github.com/spotto/server`
- the npm scope `@spotto/*`
- the Kotlin package `com.spotto.spotto`
- class names such as `SpottoColors`
- `X-Spotto-*` headers and `SPOTTO_*` env vars
- database names
- demo accounts `*@spotto.dev`
- Docker image names

## After changing the app ID

These steps happen outside the repo, and the script prints them as a reminder:

1. **Firebase:** register the new Android package and iOS bundle ID, then from `app/` run `flutterfire configure`. Until then the Android build fails, because `google-services.json` has no client for the new package.
2. **Google Cloud API keys:** update the app restrictions (package + SHA-1, and bundle ID).
3. **Sign-in and payments:**
   - Google/Apple sign-in clients
   - the PayHere mobile app registration
   - the Apple push key / App ID
4. **Stores:** if the app is already on Google Play or the App Store, a new ID creates a separate listing. Once published, keep the ID and change only `name`/`appName`.

## After changing the name: also update outside the repo

- Production `EMAIL_FROM` (Portainer stack env)
- Store listings, the website domain and DNS
- Email sending domain (SPF/DKIM)

Rows users already created (for example a group called "Spotto Crew") keep their old text.
