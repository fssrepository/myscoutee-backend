# Archived development proposals

Work on these proposals was cancelled on 2026-12-22. The descriptions below preserve the original scope for reference.

## MSC-142 · 1.6.1 stabilization and redesigns

The original proposal covered the 1.6.0 findings and the
deferred checks in 1.6.1. Revisit the redesigns below where smaller fixes
cannot meet the need.
Review the scope before implementation and repeat the [Chrome checks](#javascript-loading-at-sign-in-and-on-first-use)
for any affected client.

- **142.01** Pagination contracts — Check which clients already return
  `nextCursor` unchanged and which calculate page numbers or offsets.
  For deep pages, continue after the last sort values and unique ID using
  the matching compound index. Update clients that calculate offsets together
  with the servers. Decide separately whether exact totals are required.
  For `/activities/rates/page`, move filtering, ordering and cursor handling
  into MongoDB across Java, Go and Rust. Preserve campaign summaries,
  visibility rules and the filter counts without loading all matching ratings.
- **142.02** Shared list and dashboard behavior — Separate large response
  sections or redesign shared list loading only where screens need a new
  data flow. Preserve cross-list counts and refresh behavior.
- **142.03** Local storage — Consider per-record IndexedDB storage only
  if startup, read, write, memory and UI responsiveness measurements justify
  replacing the existing in-memory approach. Check chat `idsByChatKey`,
  context and status filters, offline writes, demo data and reset.
- **142.04** Reproduce and fix outstanding 1.6.0 defects. Complete the
  remaining checks on the affected server, web and Android builds and
  prepare the 1.6.1 stabilization release.

## MSC-143 · Reusable components and React template

Cancelled.
MSC-139 can ship independently.

- **143.01** Revisit a full React client as a
  future replacement for the small Base demonstration in the template.
  This requires a separate implementation and testing budget.
- **143.02** Keep `myscoutee-components` focused on reusable UI. Start
  with SmartList. Test row identity, ordering and cursor changes in local
  TypeScript specs without mocking Angular component internals. Keep Angular
  tests for rendering, inputs and events. Verify affected flows in both
  applications with the existing E2E suites and [Chrome checks](#javascript-loading-at-sign-in-and-on-first-use).
- **143.03** Expose one existing control through Angular Elements.
  Add small React and Vue examples in `myscoutee-components` using the same
  built Web Component without a template checkout or backend. For example,
  pass `value` to `RateComponent` and display the result of `valueChange`.
  Check both examples in headless Chrome. Keep the existing Angular imports
  and builds working without loading the examples or the Elements bundle.

## JavaScript loading at sign-in and on first use

Before and after client changes, use headless Chrome DevTools with the same
production build profile, account, data and navigation. Start each route
independently. Compare entry, sign-in and first use with a hard reload
and cache disabled, then a normal reload with a warm cache. Reuse the
[chat baseline](server-performance-1.6.0.md#msc-136-javascript-loading-before-pagination)
where applicable.

Record script names, requests, transferred and decoded bytes and cache hits.
Trace unexpected dependencies through Initiator and the build graph, including
shared imports, re-exports and type-only imports. Batch the functional checks
across the affected screens. Run profiles and npm builds serially.
