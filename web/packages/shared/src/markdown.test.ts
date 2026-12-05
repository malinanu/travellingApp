// Run with: node --experimental-strip-types --test packages/shared/src/markdown.test.ts
// (Node 22.6+; plain `node --test` on Node 23.6+.) Also checks website/site.js,
// which carries a plain-JS copy of the renderer.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import vm from 'node:vm';

import { renderMarkdown } from './markdown.ts';

// The website copy lives inside site.js's IIFE; pull the function out.
function siteRenderer(): (md: string, resolve: (u: string) => string) => string {
  const src = readFileSync(new URL('../../../../website/site.js', import.meta.url), 'utf8');
  const start = src.indexOf('function renderMarkdown(md, resolve) {');
  let depth = 0;
  let end = start;
  for (let i = src.indexOf('{', start); i < src.length; i++) {
    if (src[i] === '{') depth++;
    if (src[i] === '}' && --depth === 0) {
      end = i + 1;
      break;
    }
  }
  return vm.runInNewContext(`(${src.slice(start, end)})`);
}

const renderers = { shared: renderMarkdown, website: siteRenderer() };

// Every tag must be exactly a known element with known attributes and fully
// quoted values. Escaped quotes are &quot;, so real quotes delimit values;
// anything left over after removing them (a stray attribute, "/onerror=",
// an unbalanced quote) means text escaped into markup.
function assertSafe(html: string) {
  for (const full of html.match(/<[a-z][^>]*>/gi) ?? []) {
    const bare = full.replace(/="[^"]*"/g, '=');
    assert.match(bare, /^<(img|a|strong|em|code|p|h[2-4]|ul|ol|li|blockquote|hr)(\s+(src|alt|href|loading|target|rel)=)*\s*>$/,
      `unexpected markup: ${full}`);
    assert.doesNotMatch(full, /(src|href)="\s*javascript:/i, `javascript: URL in ${full}`);
  }
  assert.doesNotMatch(html, /<script/i);
}

for (const [name, render] of Object.entries(renderers)) {
  const r = (md: string) => render(md, (u) => u);

  test(`${name}: link inside image alt can't add attributes (audit H7)`, () => {
    const out = r("![[a](http://nonexistent.invalid/x.png)](http://y/onerror=location='javascript:alert%281%29'//)");
    assertSafe(out);
  });

  test(`${name}: hostile inputs stay inert`, () => {
    for (const md of [
      '<img src=x onerror=alert(1)>',
      '[x](javascript:alert(1))',
      '![x](javascript:alert(1))',
      '[a"onmouseover="alert(1)](http://x)',
      '![a" onerror="alert(1)](http://x/y.png)',
      '[**b**](http://x/_a_"onclick=1)',
      '`<script>alert(1)</script>`',
      '![[b](http://a/" onerror="x)](http://c/d.png)',
    ]) {
      assertSafe(r(md));
    }
  });

  test(`${name}: normal Markdown still renders`, () => {
    const out = r('Hello **world** and *you*, see [docs](https://a.b/c) ![pic](/media/raw/x.jpg) `code`');
    assert.match(out, /<strong>world<\/strong>/);
    assert.match(out, /<em>you<\/em>/);
    assert.match(out, /<a href="https:\/\/a.b\/c" target="_blank" rel="noopener noreferrer">docs<\/a>/);
    assert.match(out, /<img src="\/media\/raw\/x.jpg" alt="pic" loading="lazy">/);
    assert.match(out, /<code>code<\/code>/);
  });
}
