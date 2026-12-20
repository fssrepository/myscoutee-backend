# Server stability and follow-up work

| Work | Done | In progress | Next |
| --- | ---: | --- | --- |
| MSC-137 · Small client fixes | 5 / 5 | — | [Results](reference/server-performance-1.6.0.md#msc-137-javascript-loading-and-page-requests) |
| MSC-138 · Template servers | 2 / 2 | — | [Results](reference/server-performance-1.6.0.md#msc-138-template-server-comparison) |
| MSC-139 · Template React | On hold | — | [139.01](#msc-139--template-react-client) |
| MSC-140 · LinkedIn article | Planned | — | [140.01](#msc-140--linkedin-article-on-ai-assisted-migration) after the comparison |
| MSC-141 · Major redesigns | After MSC-140 | — | [141.01](#msc-141--major-redesigns) |

Keep item numbers stable when priorities change. Check an item off after
the affected implementations pass their focused checks. Run deployment
profiles and npm builds one at a time.

## MSC-137 · Small client fixes

Keep each change within the existing screen and data flow. In local mode,
keep the initial IndexedDB load, in-memory lookups and batched writes.
Use existing indexes and map only the selected rows. Compare HTTP and local
results where both exist. Flag larger changes for [MSC-141](#msc-141--major-redesigns).

- [x] **137.01** Backend · Reported messages — The support link drops the
  chat and message IDs. Pass both to the existing chat view. Remove the
  unused 50-message reads per report from HTTP and local dashboards while
  preserving access checks. Test an older report and denied access.
- [x] **137.02** Backend · Ratings — Use one `GET /activities/rates/page`
  per page, including the first. Remove the full-list GET from
  `HttpRatesService.queryActivitiesRatePage`. Return `rateCounters` for the
  filters in Java, Go and Rust following the `chatCounters` and `eventCounters`
  pattern. Use loaded rows for editing and offline fallback. Keep campaign
  data separate and preserve pending votes and `POST /user-rates/sync`.

  **Pair Received** — Verify the single profile card in HTTP and local mode.
  When A rates B, save only A’s individual vote (`game-card:a:b`). Keep
  `pair-average:a:b` and its score. Add A to `ratedUserIds`. Keep A’s own
  score visible on the open card through batch acknowledgement. On reload,
  hide the suggestion for A only. A sees **Single Given** and B sees
  **Single Received**. B keeps the suggestion until B votes.
- [x] **137.03** Backend · Local service providers — For `serviceIds`, use
  the existing in-memory lookup by ID. Match the visibility and ordering
  of the server query in `ServiceOfferingsService` (136.02).
- [x] **137.04** Backend · Admin lists — Reports and feedback repeat rows
  11–20 after an initial 20. Continue after the last displayed row.
  Avoid reloading the dashboard on each page of reports, feedback and
  blocked users. Keep refreshes on filter changes, actions and reloads.
- [x] **137.05** Template · Sample cards — The desktop day list requests
  page 0 of size 20, then page 1 of size 10. Prevent duplicate cards in
  HTTP and local mode. Preserve the week and month views.

### JavaScript loading at sign-in and on first use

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

## MSC-138 · Template server languages

- [x] **138.01** After stabilizing the existing Java, Go and Rust versions,
  port the template server to four more stacks — Python, Node.js,
  ASP.NET Core on current .NET and PHP. Choose the framework for each
  before porting. Keep build-time language selection and group the ports
  by feature so they share fixtures and need fewer server restarts.
- [x] **138.02** Close each port by checking its responses and recording
  throughput, p95 latency, errors and memory use with the original template
  workload. Add the four results to the [existing measurements](reference/server-performance-1.6.0.md).
  Reuse the recorded Java, Go and Rust results. Document any differences
  in hardware, data or test conditions that affect comparability.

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
