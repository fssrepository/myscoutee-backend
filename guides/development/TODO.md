# Server stability and follow-up work

| Work | Done | In progress | Next |
| --- | ---: | --- | --- |
| MSC-134 · Server | 36 / 36 | — | Complete |
| MSC-135 · Clients | 7 / 7 | — | Complete |
| MSC-136 · Pagination | 0 / 13 | — | [136.01](#pagination) |
| MSC-137 · Template servers | Planned | — | [137.01](#msc-137--template-server-languages) |
| MSC-138 · Template React | On hold | — | [138.01](#msc-138--template-react-client) |
| MSC-139 · LinkedIn article | Planned | — | [139.01](#msc-139--linkedin-article-on-ai-assisted-migration) after the comparison |

Keep item numbers stable when priorities change. Check an item off after
the affected implementations have passed their focused checks. The closing batch groups
134.05, 134.15 and 134.21–33. All six KVM deployments passed the closing checks.
Keep profiles and npm builds serial.

The MSC-134 server changes are grouped by repository in
[Base](https://github.com/fssrepository/myscoutee-base/commit/493a174b66769e9b808a107e0c94b60921f2e033),
[backend server](https://github.com/fssrepository/myscoutee-server/commit/0e49d031fa2351e5c0dd9dc5b920991c09d345f3),
[template server](https://github.com/fssrepository/myscoutee-template-server/commit/498d65868977cd6033391f41a14519f0238970fc) and
[microservices](https://github.com/fssrepository/myscoutee-microservices/commit/e27bb22de2c0c3aadc6cca0e3e317381773e9c77).
The [KVM configuration](../../config/microservices/) is in this repository.

### Verification by deployment

The numbered items track focused checks. The table counts passed requests and
scenarios separately. Each row represents one build of the product.
The KVM suite checks connections between services and does not repeat
every focused test. The last column counts measured trials after warmup.

| Product | Server | Monolith | KVM public | KVM session | KVM social and rating | KVM device and inbox | KVM trials |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Backend | Go | 95 | 20 | 19 | 4 | 5 | 3 |
| Backend | Rust | 95 | 20 | 19 | 4 | 5 | 3 |
| Backend | Java | 95 | 20 | 19 | 4 | 5 | 3 |
| Template | Go | 19 | 10 | 14 | — | 5 | 3 |
| Template | Rust | 19 | 10 | 14 | — | 5 | 3 |
| Template | Java | 19 | 10 | 14 | — | 5 | 3 |

After 134.36 the six monoliths repeated all 342 checks. The six KVM
deployments repeated 231 functional checks plus 24 service permission
checks for Go and Rust. Only the Rust Backend repeated the load test.

Device and inbox checks register and remove a temporary device, read
the inbox and verify that both protected endpoints return HTTP 401
after logout. Account deletion and recovery use disposable fixtures.

The first batch covers 134.01–04, 134.06–09 and 134.19–20. It passed
321 focused Java tests and the Go and Rust service tests. Each backend
passed 95 monolith checks. The five public responses matched the Java
1.5.2 control.

The second batch covers 134.05 and 134.10–18. All 307 targeted Java tests,
the Go suite and the Rust suite passed. Each monolith passed 95 checks and
six additional scenarios. The five public reads matched Java 1.5.2.
The tested server revision was `24c492b0`.
Asset and event IDs, payment ownership, cancellation, manager changes and
calendar ownership are backend features. The template has no equivalent
services for these checks.

The closing batch passed 406 backend and 44 template Java tests, the Go
packages and four backend Rust tests. The shared Rust suite passed
21 tests after adding the delivery checks. The template's Rust
binary has no dedicated tests. The backend also compiled with the Rust
transport feature enabled. The six monoliths passed 95 backend and
19 template checks per language. The delivery and quote follow-ups
passed 54 backend and 30 template Java tests, the shared native tests
and direct HTTP checks for current and purged quotes on Go. Monolith
and KVM checks are tracked separately.

## MSC-134 · Stability fixes for 1.6.1

Start with data access, ownership and payment errors. Reproduce each issue
in isolation and compare the affected Java, Go and Rust paths. Keep each
fix and its regression test together. Unchecked items include observations
that still need confirmation.

Keep MSC-134 server-only. Preserve existing client contracts and fix
correctness issues before performance work. If a task requires checking or
changing any client, move it to MSC-135. Reserve all pagination work,
including database queries and API cursors, for MSC-136.

### 1. Fix access and ownership errors

#### Rating ownership

- [x] **134.01** Backend — Java now resolves the signed-in profile once per rating batch.
  It rejects another owner's ID and a sync key that belongs to a different
  pair. Either participant can still update a shared meeting. A mixed HTTP
  batch on Java, Go and Rust left the other pair's stored scores unchanged.

#### Profile suggestions

- [x] **134.02** Backend — Java now checks workspace membership for both candidates and
  mutual friends. A regression test covers a friend from another workspace.
  All three HTTP modes ran on each server. Only the outside-network fixture
  returned profiles, so the two friend modes also rely on the graph test.

#### Assignment ownership

- [x] **134.03** Backend — Java, Go and Rust reject a different manager on a retained
  assignment or a different contributor on a retained entry. The existing
  transfer and removal flows keep their own authorization rules.

#### Profile status and affinity jobs

- [x] **134.04** Backend — All three workers preserve blocked, rejected and under-review
  moderation decisions during account status changes. The conditional write
  also checks for holds imposed after the initial read.
- [x] **134.05** Backend — All three workers recovered expired claims and left an
  active claim alone. Replaying a status update twice produced one outbox
  item. After stopping each worker mid-job and expiring its leases in a
  disposable database, Java reclaimed six tasks and Go and Rust reclaimed
  400 each. All three finished 400 tasks with zero outstanding.

#### Member list replacement

- [x] **134.06** Backend — Java now rejects duplicate user IDs and conflicting membership
  keys before saving a replacement. It reuses the same user lookup for
  validation and writes. Go and Rust already reject these conflicts.
- [x] **134.07** Backend — Asset synchronization now treats a removed member as inactive,
  including when no booking scope is supplied. The embedded request and
  its projection keep the deletion marker and payment history. The existing
  counter refresh uses the affected scopes. Event tickets have their own
  participation records.
- [x] **134.08** Backend — New participants inherit the shared booking window only.
  Two bookings for one person retain their separate payment references.
  New entries without request IDs no longer hide one another. A request
  ID belonging to another user is rejected before saving.
- [x] **134.09** Backend — Java now skips already deleted requests when issuing removal
  notices, as Go and Rust already did. Two successive saves after a
  removal produce a single notice.

#### Asset identifiers

- [x] **134.10** Backend — Two simultaneous creates for the same asset ID kept a single
  owner on all three servers. New assets use the existing unique sync key.
  Replacement checks all new IDs before removing old assets. No index
  migration or production data inspection was performed.

### 2. Protect payments and booking data

#### Event synchronization

- [x] **134.11** Backend — All three servers refused an unrelated payment before creating
  the event. The original payment was unchanged. Tests cover payer, event,
  occurrence and an identical retry.
- [x] **134.12** Backend — New canonical events use a shared document ID per source.
  Concurrent creates with different owners and sync keys retained one
  owner on all three servers. Existing membership copies keep their IDs.

#### Booking cancellations and payment providers

- [x] **134.13** Backend — Asset booking writes validate the payment and payer before
  saving. Removing a paid request settles it once, even when the deleted
  request remains in the audit history. The simulator confirmed that
  repeating the removal did not change either payment.

- [x] **134.14** Backend — On each server the simulator released an authorization and
  returned 30 against an existing refund of 20 for a target of 50. A second
  removal kept the total at 50. Java checks resuming a saved refund.
  Live merchant payments were outside this test.

#### Asset manager changes

- [x] **134.15** Backend — Java, Go and Rust resumed the change of manager at five
  intermediate states. Each retry left the simulator with exactly one
  EUR 100 refund on the previous payment and none on the new payment.
  The Java test also covers a lost reply.

- [x] **134.16** Backend — The asset version check now precedes the role grant. A stale
  membership change can only undo its own booking write. The grant,
  author and revision must still match on revocation. Focused Java tests
  cover conflicts and delegated managers.

#### Asset calendars

- [x] **134.17** Backend — Calendar ownership follows the account ID for linked
  profiles. The profile remains the actor for membership decisions.
  The focused checks cover account ownership and restricted visibility.
- [x] **134.18** Backend — Each server recovered an interrupted booking transfer from
  pending lifecycle work. All 117 demo and 698 E2E seed requests matched
  the corresponding asset owner. No live database was inspected.

### 3. Fix event processing and background jobs

#### Event expiry and ratings

- [x] **134.19** Backend — The expiry job no longer counts removed members as attending.
  The Java regression test checks a removed member alongside a live event
  and an invitation. Go and Rust already use the membership status.
- [x] **134.20** Backend — All three meeting upserts now select ordinary single ratings
  with a null or absent campaign ID. Both directions of the pair and the
  sync key are subject to the same restriction.

#### Tournament results for recurring events

- [x] **134.21** Backend — Stage notices and final scores use the occurrence's room
  or canonical group. Tests with two occurrences select different winners
  and exclude unrelated legacy participants when stage IDs coincide.

#### Scheduled tournament advancement

- [x] **134.22** Backend — The scheduler and organizer use the same stored roster.
  The focused checks cover room-only players, deleted members, placeholder
  seats and the existing viewer checks on public results.

#### Background batches

- [x] **134.23** Both products — The purge processed 206 messages with identical
  timestamps. It removed 204 message bodies, redacted the two retained
  quotes and kept the other participant. A reply now stores only a
  reference before checking the source. A conditional update cannot
  overwrite a concurrent redaction. Tests covered a failed cleanup and
  retry, a late reply and the race between the check and the write.
- [x] **134.24** Backend — The Java closing and counter workers consume a sorted
  MongoDB cursor. The closure test passes two batches of ineligible
  communities before applying the 100 eligible limit. Go and Rust already
  read the results with cursors.

#### Integration delivery and scheduled messages

- [x] **134.25** Backend — Go and Rust delivered five distinct insert and replacement
  snapshots, observed subscription changes and skipped hard deletes.
  Java keeps its save listener. Partial updates read the current document.
  Reconnection refreshes subscriptions without guaranteeing replay of
  writes missed during an outage.
- [x] **134.26** Backend — All three implementations passed seven calendar cases.
  The Java provider test and both native workers covered interrupted
  sends. An expired sending claim becomes UNKNOWN after two minutes,
  a fresh claim stays active and suspending a campaign during planning
  prevents new email from entering the queue.
- [x] **134.27** Both products — The six monoliths returned the localized session
  limit and English fallback. The three stored login alerts in each run
  matched the database catalog. The E2E seeds contained 396 server
  messages for the backend and 38 for the template.

### 4. Verify service boundaries

- [x] **134.28** Both products — The chat device, unread-counter and delivery
  calls use the account owner. Backend cleanup stores the affected IDs
  before deletion. Feedback cleanup now follows the Java event contract.
  The first Go KVM rollout exposed a missing permission for the direct
  call. The fix uses the existing permission for events in Go and Rust.
  All six KVM variants passed the device and inbox checks. The two Go
  deployments passed the permission checks for all 12 services. Missing
  owners and REAL/DEMO routing were exercised in isolated transport tests.
  The Java recovery test retained event IDs across a failed cleanup and
  retry. Coverage is limited to the listed operations.

### 5. Measure query and HTTP performance

Announce load tests before starting them on a shared machine. Use a quiet
host, record background CPU, memory and disk activity, and run one profile
or npm build at a time. Repeat trials disrupted by other workloads.
After a substantial change to request handling, background work or memory
use, repeat the affected scenarios and update the
[performance report](reference/server-performance-1.6.0.md). Keep the
Java 1.5.2 control and the previous results. Identify the revisions,
fixtures, CPU limits and any differences in the test setup.

#### Active help document reads

- [x] **134.29** Both products — Java selects the requested help group, type and
  language, including legacy records with absent fields. The focused tests
  passed and all five public reads matched Java 1.5.2 on the original
  monolith fixtures. Backend Java help p95 fell from 546.41 to 34.66 ms.

#### Template demo profile selector

- [x] **134.30** Template — The Java projection reduced BSON size by 35.9% on
  four fixture profiles. Java, Go and Rust returned identical role
  lists in the same order within each deployment. On KVM, requesting
  one member still took 91–96 ms. The cause remains open for follow-up.
  [Selector timings](reference/server-performance-1.6.0.md#template-demo-profile-selector)

#### Backend memory at startup

- [x] **134.31** Backend — Compared startup and warm RSS, allocation counters,
  file-backed pages and retained memory with the same five public reads.
  The warm Rust and Go RSS gap was 75.29 MiB. The Rust allocator had
  54.2 MiB free in its arenas on the diagnostic run. Kept pool and
  cache sizes unchanged. [Memory results](reference/server-performance-1.6.0.md#native-monolith-memory)

#### HTTP servers and frameworks

- [x] **134.32** Keep Go `net/http`. Direct `fasthttp` improved median throughput
  by 4.9% on Backend and 3.0% on Template. The Backend repeat reversed
  direction. The adapter failed the chat handshake and cancellation
  checks. The native WebSocket echo passed.
  [Go comparisons](reference/server-performance-1.6.0.md#direct-go-listeners-with-application-data)
- [x] **134.33** Keep Rust Axum. Both paths used the same Hyper version. With
  five recorded responses and application headers, direct Hyper gained
  6.1% throughput with identical p95. Axum led without those five headers.
  Only Axum ran with the real services and database.
  [HTTP server decision](reference/server-performance-1.6.0.md#http-server-decision)

#### Rust memory and throughput

- [x] **134.34** Two Tokio workers improved throughput in one run but used
  more memory. Limiting glibc arenas saved memory and slowed requests.
  Keep both defaults. [Measurements](reference/server-performance-1.6.0.md#rust-memory-and-throughput)

#### Go memory and throughput

- [x] **134.35** Go released heap pages after the KVM load stopped, reversing
  the memory ranking. Compare at the same load phase. Keep Go defaults.
  [Measurements](reference/server-performance-1.6.0.md#why-kvm-looks-different)

#### Server code optimization

- [x] **134.36** Catalog reads are batched and the demo selector retains fewer
  profiles. All six monoliths and six KVM deployments passed. Backend
  Rust used 139 MiB less combined RSS on KVM.
  [Rust code comparison](reference/server-performance-1.6.0.md#msc-13436-rust-code-changes)

## MSC-135 · Client dependencies and integration

Keep each change together with its affected clients, including web, mobile
and installed update tools. Check both products wherever they share the flow.

All six monolith profiles passed 342 checks in total, plus three template
admin checks. The backend passed six additional API scenarios per language.
The focused Java backend suite passed all 257 tests.
All six KVM profiles passed 240 functional checks in total, plus 24 transport
checks for Go and Rust. Each guest used the images in its own versioned lock.

### Update client

#### Debian updates with multiple server languages

- [x] **135.02** Both products — One signed catalog per language selects the
  matching Debian package. Tested all three catalogs together under a single
  local QA tag, duplicate rejection, same-language upgrades, rollback and
  rejection of a language switch. Upgrade an unsuffixed Java host once with
  the signed Java installer. Older workers cannot install a suffixed Debian
  version. The checks used disposable packages and simulated hosts. No live
  update ran. Partial image updates remain in the registry.

### API contracts used by clients

#### Event membership and booking visibility

- [x] **135.03** Backend — The summaries API applies the detailed member
  list's visibility check per event. All three servers omitted the private
  event and returned the accessible event in the same request.
- [x] **135.04** Backend — Resource state and contributions use the
  authenticated viewer's membership. An empty assignment remains empty
  for its former owner. Saved details require access. Only the person
  who booked can read the payment session and accepted policy IDs.

#### Member identifiers

- [x] **135.05** Backend — Verify the event, slot and stage before using
  event administration rights. Checked generated and imported groups,
  repeated stage IDs, mismatched parents and sibling slots.
- [x] **135.05a** Backend — Individual stage, group and booking actions
  preserve other bookings by the same participant. All three servers
  returned matching roles, membership states and organizer flags for the
  eight actions. Pending payments stayed pending.

#### Article image ownership

- [x] **135.06** Backend — The editor's abandoned uploads are deleted only
  in the editor's storage namespace. All three servers kept the other
  owner's images and all variants of retained images on disposable MinIO.

#### Event feedback targets

- [x] **135.07** Backend — Ordinary events now validate the card ID, kind
  and target against the generated cards before saving feedback. All three
  servers rejected the wrong target and accepted the matching card.

## MSC-136 · Pagination across servers and clients

Leave this work until MSC-134 and MSC-135 are complete. Address one screen
at a time. Check the HTTP and local implementations together, including
the [client load baseline](#javascript-loading-at-sign-in-and-on-first-use).

### Pagination

These observations come from the Java `v1.5.2` tags in `myscoutee-server`
and `myscoutee-template-server`. Use the recorded behavior as the comparison
baseline for each change.

- [ ] **136.01** Both products — Start with the [JavaScript loading check](#javascript-loading-at-sign-in-and-on-first-use).
  The [pre-change chat measurements](reference/server-performance-1.6.0.md#msc-136-javascript-loading-before-pagination)
  are recorded. Repeat them after the change on the same routes.

  `domain/chat/service/ChatService.java` counts matching
  chats and passes a numeric offset to MongoDB with `skip(offset)`. Message
  history uses `PageRequest.of(startIndex / pageSize, pageSize)`. Later pages
  require walking earlier entries. Check the sort keys and supporting indexes
  for each ordering before changing the cursor. Cover tied values, concurrent
  inserts and a larger first page followed by smaller pages.
- [ ] **136.02** Backend — `domain/chat/service/ChatReviewService.java` returns the latest
  50 messages for a reported conversation. After 50 newer messages the reported
  message can fall outside this preview. Verify the moderation screen with
  that case and decide how to show the surrounding messages while preserving
  the existing access checks.
- [ ] **136.03** Backend — `domain/feedback/service/FeedbackEvaluationService.java` uses
  `skip(offset)` for the evaluation rows after the event list. The response
  also includes full event lists and the viewer state. Review the client
  contract and the transition between the two lists together.
- [ ] **136.04** Backend — `CommunityCasesService.java` and `CommunityScheduledTasksService.java`
  use page numbers. Investigate continuation by `updatedAtIso` descending and ID
  ascending for cases, and by `nextDueAtIso` and ID ascending for scheduled tasks.
  Keep the separate calendar range query intact.
- [ ] **136.05** Backend — `ServiceOfferingsService.java` loads all matching service records
  before filtering by distance and language and slicing the page. Evaluate a
  bounded query while preserving rounded distances, ID tie breaks and totals.
- [ ] **136.06** Backend — `AssetsService.queryVisibleExploreAssetsPage` interprets the
  cursor as a numeric offset. Its MongoDB facet counts the matches and uses
  `$skip` and `$limit` after sorting. Check continuation for availability,
  lowest price and fewest policies, including ties and changed bookings.
  The separate unpaged request orders all matching assets by affinity.
- [ ] **136.07** Template — `domain/showcase/service/SampleCardService.java` requests a
  page number ordered by ID. Check whether a continuation from the last ID
  can preserve the sample client contract.
- [ ] **136.08** Both products — Trace chat member pages through
  `ProfileDirectoryService.pageByUserIdIn` (ordered by user ID). Backend
  resource chats also use `MemberDirectoryService.pageByOwnerAndStatus`.
  Both queries use an offset. Check membership changes between requests.
- [ ] **136.09** Backend — Include `CommunityAnnouncementsService.page` in the community
  review. The cursor is a page number even though the variable is named
  `offset`. Check notices and votes with equal publication times.
- [ ] **136.10** Backend — Check `ActivitiesInviteCandidatesService` for the boundary
  between selected invitations and parent members. The parent query uses
  `OffsetPageRequest`. Payment candidates use a page number in
  `ProfileDirectoryService`. Compare with the ordinary candidate list and
  with the contacts and event member pickers when the page size changes.
- [ ] **136.11** Backend — Review article pages in `LandingArticlesRepository` and
  admin pages in `AdminAffinityGraphService.forests`,
  `OperatorQualifiedMauReportService` and `OperatorRevenueReportService`.
  Check which queries read earlier rows for later pages.
- [ ] **136.12** Backend — Measure the number of records loaded before slicing results
  in memory. Start with `CommunityGroupsService.page`, event lists and
  checkout slots, `HomeGameCardsService`, `SavedPaymentMethodsService` and
  `AssetsService.queryTicketPage`. Separate computed slots and bounded
  snapshots from queries that load every matching document.
  Include campaign history, photo feeds, rating and feedback pages,
  resource contributions and integration event pages in that inventory.
  In `AssetAvailabilityMapper`, measure both the per-request overlap checks
  and the daily statistics computed for the entire requested date range
  before slicing. Preserve the totals and the distinction between pending
  requests and committed bookings.
- [ ] **136.13** Both products — In the local chat repository, check the page around a
  target message, equal timestamps and a larger first page. For the backend
  also check local announcements, cases, scheduled tasks and service offerings.
  Compare the IDs returned over HTTP and from IndexedDB with the same data.

### JavaScript loading at sign-in and on first use

Repeat the first step of 136.01 for each affected screen when moving code
into a shared module, changing an import, re-export or dependency, or
changing behavior for other consumers. Include local imports, package entry
points, shared services, components and utilities such as `AppUtils`. Identify
every affected entry point and lazy route, including indirect consumers.
Capture the baseline in Chrome DevTools **before editing**. Use the same
release build profile, account, data and navigation sequence in both runs.

1. In Network, preserve the log and filter by JS. Record the sign-in page,
   sign-in itself and the first opening of each affected route separately.
   Start each route comparison from the same entry point so a previously
   visited screen cannot hide a new shared dependency.
   Start with a hard reload (`Ctrl+Shift+R`) and **Disable cache** checked.
2. Uncheck **Disable cache**, warm the cache, then repeat with a normal reload
   (`Ctrl+R`) and the same sign-in and navigation steps. Clear only the request
   log between captures. Keep the browser cache for the warm run.
3. For each step and cache condition, record script requests, chunk names,
   transferred bytes, resource sizes and cache hits. Use **Initiator** to
   trace unexpected requests. Check the build's module graph or source maps
   for unrelated classes included inside an existing chunk. Check that
   type-only imports such as `ListQuery` and `PageResult` emit no runtime import.
4. Repeat both runs after the change. Compare each step with its baseline,
   including code that moved from first use to sign-in. Resolve unexpected
   dependencies in the shared implementation and keep the same behavior on
   every affected screen. Avoid screen-specific workarounds.

For any future client change, check HTTP and local IndexedDB behavior separately.
Verify that only the requested page is read and that opening the affected lazy
route does not pull in unrelated runtime dependencies.

## MSC-137 · Template server languages

- [ ] **137.01** After stabilizing the existing Java, Go and Rust versions,
  port the template server to four more stacks — Python, Node.js,
  ASP.NET Core on current .NET and PHP. Choose the framework for each
  before porting. Keep build-time language selection and group the ports
  by feature so they share fixtures and need fewer server restarts.
- [ ] **137.02** Close each port by checking its responses and recording
  throughput, p95 latency, errors and memory use with the original template
  workload. Add the four results to the [existing measurements](reference/server-performance-1.6.0.md).
  Reuse the recorded Java, Go and Rust results. Document any differences
  in hardware, data or test conditions that affect comparability.

## MSC-138 · Template React client

- [ ] **138.01** On hold. Revisit React as a build-time client choice for
  the template only after a separate decision on scope and repository.

## MSC-139 · LinkedIn article on AI-assisted migration

- [ ] **139.01** Build the article around the original Java application,
  the Go and Rust migration, and the four additional template ports.
  If AI makes switching languages easier, how much weight should developer
  convenience carry? Use the seven-way comparison to show where throughput,
  latency and memory use would change the choice and where they would not.
