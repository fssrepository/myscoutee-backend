# Server stability and follow-up work

| Work | Status |
| --- | --- |
| [MSC-139 · Template React](#msc-139--template-react-client) | On hold |
| [MSC-140 · LinkedIn article](#msc-140--linkedin-article-on-ai-assisted-migration) | Planned |
| [MSC-141 · Major redesigns](#msc-141--major-redesigns) | After MSC-140 |

Keep item numbers stable when priorities change. Check an item off after
the affected implementations pass their focused checks. Run deployment
profiles and npm builds one at a time.

## MSC-139 · Template React client

- [ ] **139.01** On hold. Revisit React as a build-time client choice for
  the template only after a separate decision on scope and repository.

## MSC-140 · LinkedIn article on AI-assisted migration

- [ ] **140.01** Build the article around the original Java application,
  the Go and Rust migration, and the four additional template ports.
  If AI makes switching languages easier, how much weight should developer
  convenience carry? Use the seven-way comparison to show where throughput,
  latency and memory use would change the choice and where they would not.
  Reuse the December 19 Codex session *Vizsgáld meg a MyScoutee-t* and its saved conversation
  *Backendnyelvek piaci részesedése*. For Python, identify which expensive
  operations run in native C/C++ libraries and which business logic the
  migration actually replaces. Explain how that split affects the results.
  Distinguish public website deployments, developer survey responses and
  language popularity. Could AI-assisted migration shift language choices
  for new projects faster than the installed base changes? Label forecasts
  separately from measured trends.

## MSC-141 · Major redesigns

After the [LinkedIn article](#msc-140--linkedin-article-on-ai-assisted-migration), revisit these only if the smaller changes cannot meet the need.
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
