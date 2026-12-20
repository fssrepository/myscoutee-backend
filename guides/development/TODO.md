# Server stability and follow-up work

| Work | Status |
| --- | --- |
| [MSC-139 · Shared frontend and reusable components](#msc-139--shared-frontend-and-reusable-components) | Proposed |
| [MSC-141 · Major redesigns](#msc-141--major-redesigns) | After the LinkedIn article is published |
| [MSC-142 · Full React template client](#msc-142--full-react-template-client) | Deferred beyond the current credit budget |

Allow roughly **5,000–10,000 credits** for manual testing, fixes, releases
and deployment, including Netcup. Adjust this estimate as the remaining
work becomes clearer.

Keep item numbers stable when priorities change. Check an item off after
the affected implementations pass their focused checks. Run deployment
profiles and npm builds one at a time.

## MSC-139 · Shared frontend and reusable components

Keep both applications on Angular. Prioritize maintaining shared behavior
once and testing it independently. The proposed order is below.

- [ ] **139.02** Compare the two clients' Firebase sign-in, session, device
  registration and push flows first. Distinguish missing template support
  from deliberate product differences. Evaluate `myscoutee-base/frontend`
  for shared logic, keeping Android, iOS and Huawei capabilities available
  to both clients through `myscoutee-mobile`. Verify native sign-in and
  notification delivery on target devices. Apply the same review to chat,
  calls, profiles and localization. Keep branding, deployment settings and
  product-specific features in the applications.
- [ ] **139.03** Keep `myscoutee-components` focused on reusable UI. Start
  with SmartList. Test row identity, ordering and cursor changes in local
  TypeScript specs without mocking Angular component internals. Keep Angular
  tests for rendering, inputs and events. Verify affected flows in both
  applications with the existing E2E suites and [Chrome checks](#javascript-loading-at-sign-in-and-on-first-use).
- [ ] **139.04** Expose one existing control through Angular Elements.
  Add small React and Vue examples in `myscoutee-components` using the same
  built Web Component without a template checkout or backend. For example,
  pass `value` to `RateComponent` and display the result of `valueChange`.
  Check both examples in headless Chrome. Keep the existing Angular imports
  and builds working without loading the examples or the Elements bundle.

## MSC-141 · Major redesigns

Revisit these only if the smaller changes cannot meet the need.
Review the scope before implementation and repeat the [Chrome checks](#javascript-loading-at-sign-in-and-on-first-use)
for any affected client.

- [ ] **141.01** Pagination contracts — Check which clients already return
  `nextCursor` unchanged and which calculate page numbers or offsets.
  For deep pages, continue after the last sort values and unique ID using
  the matching compound index. Update clients that calculate offsets together
  with the servers. Decide separately whether exact totals are required.
  For `/activities/rates/page`, move filtering, ordering and cursor handling
  into MongoDB across Java, Go and Rust. Preserve campaign summaries,
  visibility rules and the filter counts without loading all matching ratings.
- [ ] **141.02** Shared list and dashboard behavior — Separate large response
  sections or redesign shared list loading only where screens need a new
  data flow. Preserve cross-list counts and refresh behavior.
- [ ] **141.03** Local storage — Consider per-record IndexedDB storage only
  if startup, read, write, memory and UI responsiveness measurements justify
  replacing the existing in-memory approach. Check chat `idsByChatKey`,
  context and status filters, offline writes, demo data and reset.

## MSC-142 · Full React template client

- [ ] **142.01** Deferred from 139.01. Revisit a full React client as a
  build-time option alongside Angular in the existing template frontend
  repository only when a future budget covers implementation and testing.

## JavaScript loading at sign-in and on first use

Before and after client changes, use headless Chrome DevTools with the same
production build profile, account, data and navigation. Start each route
independently. Compare entry, sign-in and first use with a hard reload
and cache disabled, then a normal reload with a warm cache. Reuse the
[chat baseline](reference/server-performance-1.6.0.md#msc-136-javascript-loading-before-pagination)
where applicable.

Record script names, requests, transferred and decoded bytes and cache hits.
Trace unexpected dependencies through Initiator and the build graph, including
shared imports, re-exports and type-only imports. Batch the functional checks
across the affected screens. Run profiles and npm builds serially.
