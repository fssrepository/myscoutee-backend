# Server stability and follow-up work

| Work | Status |
| --- | --- |
| [MSC-141 · 1.6.0 release](#msc-141--160-release) | Awaiting release decision |
| [MSC-142 · 1.6.1 stabilization and redesigns](#msc-142--161-stabilization-and-redesigns) | Subject to available credits |
| [MSC-143 · Reusable components and React template](#msc-143--reusable-components-and-react-template) | On hold indefinitely |

Allow roughly **5,000–10,000 credits** for manual testing, fixes, releases
and deployment, including Netcup. Adjust this estimate as the remaining
work becomes clearer.

Keep item numbers stable when priorities change. Check an item off after
the affected implementations pass their focused checks. Run deployment
profiles and npm builds one at a time.

## MSC-141 · 1.6.0 release

Use the normal release process for 1.6.0 after reviewing the
[MSC-139 verification results](frontend-sharing.md#msc-13906--dating-lite-on-go).
Record the checks that ran and carry gaps and known issues into MSC-142.

- [ ] **141.01** Prepare the 1.6.0 release from the verified revisions.
  Replace snapshot locks with published dependencies. Verify the backend's
  `FRONTEND_RELEASE_TOKEN` can publish the pinned frontend revision. Confirm
  each app's origin and the backend's `ANDROID_GOOGLE_SERVICES_BASE64`
  client configuration. Keep `ANDROID_SIGN` off on GitHub. Verify the
  unsigned APK in the calling repository's Maven registry and the web and
  Android files in the frontend owner's release. Both use the same version.
  Keep the template independent of the backend's Firebase project.
  Follow the [standard release process](releases/BUILDING.md). Publish the
  versioned packages to their registries, push and verify the Docker images,
  and publish the signed artifacts and update metadata on GitHub Releases.
  Publish the Base React example alongside the other Base packages.
  Keep `FRONTEND_FRAMEWORK` unset or set to `angular` for the application release.
  Trigger the GitHub Actions frontend matrix once per release. Use the pinned
  frontend submodule for the backend and the embedded frontend for the template.
  Before offering a direct APK update, sign the verified unsigned APK locally
  with the existing app key, verify the certificate and attach the installable
  APK. Keep Play Store submission manual. Advertise each build only after
  verifying availability to everyone on that channel. Use the existing
  `LAB_MOBILE_BUILDS` overrides for `apk` and `play` independently. Verify
  the Play notification destination on a Play installation after publication.
  Record completed and outstanding checks in the release notes.
- [ ] **141.02** Use the updater to install the published backend release on
  Netcup. Verify the deployed version, service readiness and frontend entry.
- [ ] **141.03** Check installation and updates on the available device
  using the signed APK from that release without rebuilding it. After
  the Netcup update in 141.02, the device owner will manually check
  native Firebase sign-in and push delivery against the deployed backend.

## MSC-142 · 1.6.1 stabilization and redesigns

Subject to available credits, address the 1.6.0 findings and complete the
deferred checks in 1.6.1. Revisit the redesigns below where smaller fixes
cannot meet the need.
Review the scope before implementation and repeat the [Chrome checks](#javascript-loading-at-sign-in-and-on-first-use)
for any affected client.

- [ ] **142.01** Pagination contracts — Check which clients already return
  `nextCursor` unchanged and which calculate page numbers or offsets.
  For deep pages, continue after the last sort values and unique ID using
  the matching compound index. Update clients that calculate offsets together
  with the servers. Decide separately whether exact totals are required.
  For `/activities/rates/page`, move filtering, ordering and cursor handling
  into MongoDB across Java, Go and Rust. Preserve campaign summaries,
  visibility rules and the filter counts without loading all matching ratings.
- [ ] **142.02** Shared list and dashboard behavior — Separate large response
  sections or redesign shared list loading only where screens need a new
  data flow. Preserve cross-list counts and refresh behavior.
- [ ] **142.03** Local storage — Consider per-record IndexedDB storage only
  if startup, read, write, memory and UI responsiveness measurements justify
  replacing the existing in-memory approach. Check chat `idsByChatKey`,
  context and status filters, offline writes, demo data and reset.
- [ ] **142.04** Reproduce and fix outstanding 1.6.0 defects. Complete the
  remaining checks on the affected server, web and Android builds and
  prepare the 1.6.1 stabilization release.
## MSC-143 · Reusable components and React template

**On hold indefinitely.** Revisit only if the work becomes a priority again.
MSC-139 can ship independently.

- [ ] **143.01** Revisit a full React client as a
  future replacement for the small Base demonstration in the template.
  This requires a separate implementation and testing budget.
- [ ] **143.02** Keep `myscoutee-components` focused on reusable UI. Start
  with SmartList. Test row identity, ordering and cursor changes in local
  TypeScript specs without mocking Angular component internals. Keep Angular
  tests for rendering, inputs and events. Verify affected flows in both
  applications with the existing E2E suites and [Chrome checks](#javascript-loading-at-sign-in-and-on-first-use).
- [ ] **143.03** Expose one existing control through Angular Elements.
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
[chat baseline](reference/server-performance-1.6.0.md#msc-136-javascript-loading-before-pagination)
where applicable.

Record script names, requests, transferred and decoded bytes and cache hits.
Trace unexpected dependencies through Initiator and the build graph, including
shared imports, re-exports and type-only imports. Batch the functional checks
across the affected screens. Run profiles and npm builds serially.
