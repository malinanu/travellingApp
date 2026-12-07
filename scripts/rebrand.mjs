#!/usr/bin/env node
// Rebrand the whole product from one file: brand/brand.json.
//
//   node scripts/rebrand.mjs                       apply brand/brand.json
//   node scripts/rebrand.mjs --name Wanderly --app-id com.wanderly.app --domain wanderly.app
//                                                   edit brand.json, then apply
//   node scripts/rebrand.mjs --check               CI: fail if anything is out of date
//
// What it writes (all generated, never edit by hand):
//   app/lib/core/brand.g.dart               Flutter strings (name, domain, emails)
//   app/android/brand.properties            Android applicationId + launcher label
//   app/ios/Flutter/Brand.xcconfig          iOS display name (Info.plist reads it)
//   app/ios/Runner.xcodeproj/project.pbxproj  iOS bundle IDs
//   server/internal/brand/brand.go          Go API (emails, SMS, checkout pages)
//   web/packages/shared/src/brand.ts        admin + vendor portals
//   website/*.html, site.js                 old name/emails/domain → new
//   web app icons + website icon            copied from brand/icon.svg, apple-icon.png
//   app launcher icons                      from brand/app-icon*.png via flutter_launcher_icons
//
// Internal identifiers stay as they are on purpose: the Dart package (spotto),
// Go module, @spotto/* npm scope, Kotlin package, SpottoColors etc., X-Spotto-*
// headers, SPOTTO_* env vars and database names. Users never see them, and
// renaming them would churn every file for no gain.

import { createHash } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { copyFileSync, existsSync, mkdirSync, readFileSync, readdirSync, statSync, writeFileSync } from 'node:fs';
import { dirname, join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = join(dirname(fileURLToPath(import.meta.url)), '..');
const BRAND_DIR = join(ROOT, 'brand');
const BRAND_FILE = join(BRAND_DIR, 'brand.json');
const APPLIED_FILE = join(BRAND_DIR, '.applied.json');

const FIELDS = {
  name: 'Product name shown everywhere (app, emails, portals, website)',
  appName: 'Label under the app icon (keep it short, ≤12 characters)',
  tagline: 'One-line description (email footer)',
  androidApplicationId: 'Android package, e.g. com.example.app',
  iosBundleId: 'iOS bundle ID, e.g. com.example.app',
  domain: 'Public domain used in share links (no https://)',
  helloEmail: 'General contact address',
  supportEmail: 'Support address',
  partnersEmail: 'Business/vendor contact address',
  iconBackground: 'Android adaptive icon background colour (#RRGGBB)',
};

// ---------- args ----------
const args = process.argv.slice(2);
const check = args.includes('--check');
const edits = {};
for (let i = 0; i < args.length; i++) {
  const a = args[i];
  if (a === '--check') continue;
  if (a === '--help' || a === '-h') usage(0);
  if (!a.startsWith('--')) usage(1, `unexpected argument: ${a}`);
  const key = a.slice(2).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
  const value = args[++i];
  if (value === undefined) usage(1, `${a} needs a value`);
  if (key === 'appId') {
    edits.androidApplicationId = value;
    edits.iosBundleId = value;
  } else if (key in FIELDS) {
    edits[key] = value;
  } else {
    usage(1, `unknown option ${a}`);
  }
}
if (check && Object.keys(edits).length) usage(1, '--check cannot be combined with edits');

function usage(code, msg) {
  if (msg) console.error(`rebrand: ${msg}\n`);
  console.log('Usage: node scripts/rebrand.mjs [--check] [--app-id ID] [--<field> value ...]\n\nFields (brand/brand.json):');
  for (const [k, v] of Object.entries(FIELDS)) console.log(`  --${k.replace(/[A-Z]/g, (c) => '-' + c.toLowerCase()).padEnd(24)} ${v}`);
  process.exit(code);
}

// ---------- load + validate ----------
const brand = { ...JSON.parse(readFileSync(BRAND_FILE, 'utf8')), ...edits };
const problems = [];
for (const k of Object.keys(FIELDS)) if (typeof brand[k] !== 'string' || !brand[k].trim()) problems.push(`${k} is missing`);
const appIdRe = /^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z][a-zA-Z0-9_]*)+$/;
if (!appIdRe.test(brand.androidApplicationId)) problems.push('androidApplicationId must look like com.example.app (letters, digits, _; no hyphens)');
if (!/^[a-zA-Z0-9-]+(\.[a-zA-Z0-9-]+)+$/.test(brand.iosBundleId)) problems.push('iosBundleId must look like com.example.app');
if (!/^[a-z0-9-]+(\.[a-z0-9-]+)+$/.test(brand.domain)) problems.push('domain must be a bare lowercase domain, e.g. example.app');
for (const k of ['helloEmail', 'supportEmail', 'partnersEmail']) if (!/^[^\s@]+@[^\s@]+$/.test(brand[k] || '')) problems.push(`${k} must be an email address`);
for (const k of ['name', 'appName', 'tagline']) if (/[<>"`\\$]/.test(brand[k] || '')) problems.push(`${k} must not contain < > " \` \\ or $`);
if (!/^#[0-9a-fA-F]{6}$/.test(brand.iconBackground)) problems.push('iconBackground must be #RRGGBB');
if (brand.appName && brand.appName.length > 12) console.warn(`rebrand: note: appName "${brand.appName}" is over 12 characters and may be cut off under the icon.`);
if (problems.length) {
  console.error('rebrand: brand.json is invalid:\n  - ' + problems.join('\n  - '));
  process.exit(1);
}

const applied = existsSync(APPLIED_FILE) ? JSON.parse(readFileSync(APPLIED_FILE, 'utf8')) : { ...brand };

// ---------- helpers ----------
const changed = [];
const stale = [];
function put(rel, content) {
  const p = join(ROOT, rel);
  const old = existsSync(p) ? readFileSync(p, 'utf8') : null;
  if (old === content) return;
  if (check) stale.push(rel);
  else {
    mkdirSync(dirname(p), { recursive: true });
    writeFileSync(p, content);
    changed.push(rel);
  }
}
function putFile(rel, srcRel) {
  const src = join(ROOT, srcRel);
  const dst = join(ROOT, rel);
  if (existsSync(dst) && readFileSync(dst).equals(readFileSync(src))) return;
  if (check) stale.push(rel);
  else {
    copyFileSync(src, dst);
    changed.push(rel);
  }
}
const dartStr = (s) => `'${s.replace(/\\/g, '\\\\').replace(/'/g, "\\'").replace(/\$/g, '\\$')}'`;
const goStr = (s) => JSON.stringify(s);
const tsStr = (s) => `'${s.replace(/\\/g, '\\\\').replace(/'/g, "\\'")}'`;
const xcconfigStr = (s) => s.replace(/\/\//g, '/$()/');
const hash = (rel) => (existsSync(join(ROOT, rel)) ? createHash('sha256').update(readFileSync(join(ROOT, rel))).digest('hex') : '');
const HEADER = 'GENERATED by scripts/rebrand.mjs from brand/brand.json. Do not edit; run `node scripts/rebrand.mjs`.';

// ---------- Flutter ----------
put('app/lib/core/brand.g.dart', `// ${HEADER}
// ignore_for_file: constant_identifier_names

/// Product name shown to travellers.
const String kBrandName = ${dartStr(brand.name)};

/// Label under the app icon.
const String kBrandAppName = ${dartStr(brand.appName)};

/// Public domain for share links (no scheme).
const String kBrandDomain = ${dartStr(brand.domain)};

const String kBrandHelloEmail = ${dartStr(brand.helloEmail)};
const String kBrandSupportEmail = ${dartStr(brand.supportEmail)};
const String kBrandPartnersEmail = ${dartStr(brand.partnersEmail)};
`);

put('app/android/brand.properties', `# ${HEADER}
applicationId=${brand.androidApplicationId}
appName=${brand.appName.replace(/\\/g, '\\\\')}
`);

put('app/ios/Flutter/Brand.xcconfig', `// ${HEADER}
BRAND_NAME = ${xcconfigStr(brand.name)}
BRAND_APP_NAME = ${xcconfigStr(brand.appName)}
`);

{
  const rel = 'app/ios/Runner.xcodeproj/project.pbxproj';
  const src = readFileSync(join(ROOT, rel), 'utf8');
  const out = src.replace(/PRODUCT_BUNDLE_IDENTIFIER = ("?)([^;"]+)\1;/g, (_, _q, id) => {
    const suffix = id.endsWith('.RunnerTests')
      ? '.RunnerTests'
      : id.endsWith('.ShareExtension')
        ? '.ShareExtension'
        : '';
    return `PRODUCT_BUNDLE_IDENTIFIER = ${brand.iosBundleId}${suffix};`;
  });
  put(rel, out);
}

put('app/flutter_launcher_icons.yaml', `# ${HEADER}
# Launcher icons come from brand/app-icon.png (iOS + legacy Android) and
# brand/app-icon-foreground.png (Android adaptive). rebrand.mjs runs
# flutter_launcher_icons whenever those images change.
flutter_launcher_icons:
  android: "ic_launcher"
  ios: true
  image_path: "../brand/app-icon.png"
  remove_alpha_ios: true
  adaptive_icon_background: "${brand.iconBackground}"
  adaptive_icon_foreground: "../brand/app-icon-foreground.png"
  adaptive_icon_monochrome: "../brand/app-icon-foreground.png"
  # brand/app-icon-foreground.png already carries the adaptive-icon safe zone.
  adaptive_icon_foreground_inset: 0
`);

// ---------- Go API ----------
put('server/internal/brand/brand.go', `// Code generated by scripts/rebrand.mjs from brand/brand.json. DO NOT EDIT.

// Package brand holds the product's user-facing name and contact details.
// Run \`node scripts/rebrand.mjs\` from the repo root to change them.
package brand

const (
	// Name is the product name shown to users in emails, SMS and pages.
	Name = ${goStr(brand.name)}
	// Tagline is the one-line description used in email footers.
	Tagline = ${goStr(brand.tagline)}
	// Domain is the public domain used in share links (no scheme).
	Domain = ${goStr(brand.domain)}
	// HelloEmail, SupportEmail and PartnersEmail are the contact addresses.
	HelloEmail    = ${goStr(brand.helloEmail)}
	SupportEmail  = ${goStr(brand.supportEmail)}
	PartnersEmail = ${goStr(brand.partnersEmail)}
)
`);

// ---------- Web portals ----------
put('web/packages/shared/src/brand.ts', `// ${HEADER}

/** Product name shown in the portals. */
export const BRAND_NAME = ${tsStr(brand.name)};
/** Public domain for share links (no scheme). */
export const BRAND_DOMAIN = ${tsStr(brand.domain)};
export const BRAND_HELLO_EMAIL = ${tsStr(brand.helloEmail)};
export const BRAND_SUPPORT_EMAIL = ${tsStr(brand.supportEmail)};
export const BRAND_PARTNERS_EMAIL = ${tsStr(brand.partnersEmail)};
`);

for (const app of ['web/admin/app', 'web/vendor/app']) {
  putFile(`${app}/icon.svg`, 'brand/icon.svg');
  putFile(`${app}/apple-icon.png`, 'brand/apple-icon.png');
}
putFile('website/assets/icon.svg', 'brand/icon.svg');

// ---------- Static website: swap the previously applied values ----------
{
  const pairs = ['helloEmail', 'supportEmail', 'partnersEmail', 'domain', 'name']
    .filter((k) => applied[k] && applied[k] !== brand[k])
    .map((k) => [applied[k], brand[k]]);
  if (pairs.length) {
    const files = [];
    const walk = (dir) => {
      for (const f of readdirSync(dir)) {
        const p = join(dir, f);
        if (f === 'node_modules' || f === 'cms' || f === 'tests' || f.startsWith('.')) continue;
        if (statSync(p).isDirectory()) walk(p);
        else if (/\.(html|js|css|webmanifest|xml|txt)$/.test(f)) files.push(p);
      }
    };
    walk(join(ROOT, 'website'));
    // Plus the few user-visible strings that live in config, not code.
    for (const rel of ['website/cms/payload.config.ts', 'website/cms/seed-data.json', '.env.example', 'server/.env.example']) {
      if (existsSync(join(ROOT, rel))) files.push(join(ROOT, rel));
    }
    for (const p of files) {
      let s = readFileSync(p, 'utf8');
      const before = s;
      for (const [from, to] of pairs) s = s.replace(new RegExp(`\\b${from.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\b`, 'g'), to);
      if (s !== before) put(relative(ROOT, p), s);
    }
  }
}

// ---------- CI workflows: old app IDs → new ----------
{
  const pairs = ['iosBundleId', 'androidApplicationId']
    .filter((k) => applied[k] && applied[k] !== brand[k])
    .map((k) => [applied[k], brand[k]]);
  if (pairs.length) {
    const dir = join(ROOT, '.github/workflows');
    for (const f of readdirSync(dir)) {
      if (!/\.ya?ml$/.test(f)) continue;
      let s = readFileSync(join(dir, f), 'utf8');
      const before = s;
      for (const [from, to] of pairs) s = s.split(from).join(to);
      if (s !== before) put(`.github/workflows/${f}`, s);
    }
  }
}

// ---------- App launcher icons ----------
const iconSources = ['brand/app-icon.png', 'brand/app-icon-foreground.png'];
const iconHash = iconSources.map(hash).join(':') + ':' + brand.iconBackground;
let iconsPending = false;
if (applied.iconHash && applied.iconHash !== iconHash) {
  if (check) stale.push('app launcher icons (brand/app-icon*.png changed)');
  else iconsPending = !runLauncherIcons();
}

// ---------- Guard: no hard-coded product name in user-facing strings ----------
const leaks = check ? findHardcodedName(brand.name) : [];

// ---------- finish ----------
if (check) {
  if (stale.length || leaks.length) {
    if (stale.length) console.error('rebrand: out of date, run `node scripts/rebrand.mjs`:\n  - ' + stale.join('\n  - '));
    if (leaks.length) {
      console.error(`rebrand: "${brand.name}" is hard-coded in user-facing strings; use the brand constant instead`);
      console.error('  (kBrandName in Dart, brand.Name in Go, BRAND_NAME in TS):\n  - ' + leaks.join('\n  - '));
    }
    process.exit(1);
  }
  console.log('rebrand: everything matches brand/brand.json');
  process.exit(0);
}

if (Object.keys(edits).length) writeFileSync(BRAND_FILE, JSON.stringify(brand, null, 2) + '\n');
writeFileSync(APPLIED_FILE, JSON.stringify({ ...brand, iconHash: iconsPending ? applied.iconHash ?? '' : iconHash }, null, 2) + '\n');

console.log(changed.length ? `rebrand: updated\n  - ${changed.join('\n  - ')}` : 'rebrand: nothing to change');
if (iconsPending) console.log('\nrebrand: launcher icons NOT regenerated (Flutter not found). Install Flutter and run this again.');
if (applied.androidApplicationId !== brand.androidApplicationId || applied.iosBundleId !== brand.iosBundleId) {
  console.log(`
rebrand: the app ID changed. Things outside this repo that are tied to it:
  1. Firebase: register the new IDs, then from app/ run \`flutterfire configure\`
     (rewrites google-services.json, GoogleService-Info.plist, firebase_options.dart).
  2. Google Cloud: update the API key restrictions (package + SHA-1 / bundle ID).
  3. Google/Apple sign-in OAuth clients, PayHere app registration, Apple push key.
  4. Already on Google Play / App Store? A new ID is a NEW listing; keep the old ID
     there and change only the name instead.`);
}

function runLauncherIcons() {
  // FLUTTER may point at a flutter binary outside PATH; dart sits next to it.
  const flutter = process.env.FLUTTER || 'flutter';
  const dart = process.env.FLUTTER ? join(dirname(process.env.FLUTTER), 'dart') : 'dart';
  try {
    execFileSync(flutter, ['--version'], { stdio: 'ignore' });
  } catch {
    return false;
  }
  const appDir = join(ROOT, 'app');
  console.log('rebrand: regenerating launcher icons…');
  execFileSync(flutter, ['pub', 'get'], { cwd: appDir, stdio: 'inherit' });
  execFileSync(dart, ['run', 'flutter_launcher_icons', '-f', 'flutter_launcher_icons.yaml'], { cwd: appDir, stdio: 'inherit' });
  changed.push('app launcher icons (android/ios)');
  return true;
}

function findHardcodedName(name) {
  const esc = name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  // The name as a whole word inside a quoted string, not an X-Name- header.
  const inString = new RegExp(`(['"\`])(?:(?!\\1).)*(?<![\\w-])(?<!X-)${esc}(?![\\w-])`);
  // JSX text: >…Name…< on one line, or a text-only line inside an element.
  const inJsxText = new RegExp(`(>[^<>{}]*|^\\s*[^<>{}=;()'"\`]*)(?<![\\w-])${esc}(?![\\w-])[^<>{}]*(<|$)`);
  const roots = [
    ['app/lib', /\.dart$/, /\.g\.dart$/],
    ['server', /\.go$/, /(_test\.go|\/brand\/brand\.go|\/seed\/|\/cmd\/|\/gendata\/)/],
    ['web/admin', /\.(tsx?|jsx?)$/, /(node_modules|\.next)/],
    ['web/vendor', /\.(tsx?|jsx?)$/, /(node_modules|\.next)/],
    ['web/packages/shared/src', /\.(tsx?)$/, /(brand\.ts|\.test\.ts)$/],
  ];
  const out = [];
  for (const [dir, want, skip] of roots) {
    const walk = (d) => {
      for (const f of readdirSync(d)) {
        const p = join(d, f);
        const rel = relative(ROOT, p);
        if (skip.test(rel) || f.startsWith('.')) continue;
        if (statSync(p).isDirectory()) walk(p);
        else if (want.test(f)) {
          readFileSync(p, 'utf8').split('\n').forEach((line, i) => {
            const code = line.replace(/^\s*(\/\/|\*|\/\*).*$/, '').replace(/\s\/\/\s.*$/, '');
            if (inString.test(code) || (/\.[jt]sx$/.test(f) && inJsxText.test(code))) out.push(`${rel}:${i + 1}`);
          });
        }
      }
    };
    walk(join(ROOT, dir));
  }
  return out;
}
