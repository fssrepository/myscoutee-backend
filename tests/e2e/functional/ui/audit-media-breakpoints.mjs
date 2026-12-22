#!/usr/bin/env node
import { readdir, readFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('../../../../frontend/angular/src/', import.meta.url));
const findings = [];
const mobile = '(max-width: 760px)';

for (const name of await readdir(root, { recursive: true })) {
  if (!/\.(?:scss|css|html|ts|js)$/.test(name) || name.endsWith('.spec.ts')) continue;
  const source = await readFile(path.join(root, name), 'utf8');
  const standalone = name.endsWith('.css') || name.endsWith('.js');
  const report = (index, message) => findings.push(`${name}:${source.slice(0, index).split('\n').length} ${message}`);

  // Container queries measure the space inside a component, independently of the viewport.
  for (const match of source.matchAll(/@media\s*([^{}]+)\{|matchMedia\??\.?\(\s*['"`]([^'"`]+)['"`]/g)) {
    const query = (match[1] ?? match[2]).trim();
    if (!/\bwidth\b/i.test(query)) continue;
    if (standalone && query === mobile) continue;
    report(match.index, `Unexpected viewport query "${query}". Use ui.mobile or MOBILE_VIEWPORT_QUERY.`);
  }

  for (const match of source.matchAll(/\b(?:innerWidth\s*(?:<=?|>=?)\s*\d+|mobileBreakpointPx\b)/g)) {
    report(match.index, 'Use isMobileViewport() for layout selection.');
  }

  const blocks = [...source.matchAll(/^@include ui\.mobile\s*\{/gm)];
  if (blocks.length > 1) report(blocks[1].index, 'Combine top-level mobile overrides.');
}

if (findings.length) {
  console.error(findings.join('\n'));
  process.exitCode = 1;
} else {
  console.log(`Frontend viewport checks passed for ${mobile}.`);
}
