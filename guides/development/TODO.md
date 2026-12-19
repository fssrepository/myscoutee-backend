# Server stability and follow-up work

| Work | Done | In progress | Next |
| --- | ---: | --- | --- |
| MSC-134 · Server | 18 / 33 | 134.05, 134.15, 134.21–27 | [134.28](#4-verify-service-boundaries) |
| MSC-135 · Clients | 0 / 7 | — | [135.01](#javascript-loading-at-sign-in-and-on-first-use) |
| MSC-136 · Pagination | 0 / 13 | — | [136.01](#pagination) |

Keep item numbers stable when priorities change. Check an item off after
the affected implementations have passed their focused checks. The closing batch groups
134.05, 134.15 and 134.21–33. Verify KVM once at the end of MSC-134.
Keep profiles and npm builds serial.

The first batch covers 134.01–04, 134.06–09 and 134.19–20. It passed
321 focused Java tests and the Go and Rust service tests. Each backend
passed 95 monolith checks. The five public responses matched the Java
1.5.2 control. KVM verification is still pending for this batch.

The second batch covers 134.05 and 134.10–18. All 307 targeted Java tests,
the Go suite and the Rust suite passed. Each monolith passed 95 checks and
six additional scenarios. The five public reads matched Java 1.5.2.
The tested server revision was `24c492b0`. KVM checks remain pending.
Asset and event IDs, payment ownership, cancellation, manager changes and
calendar ownership are backend features. The template has no equivalent
services for these checks.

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
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/1c542a500f04cec8ede42f683d9e52d46f1387b5)

#### Profile suggestions

- [x] **134.02** Backend — Java now checks workspace membership for both candidates and
  mutual friends. A regression test covers a friend from another workspace.
  All three HTTP modes ran on each server. Only the outside-network fixture
  returned profiles, so the two friend modes also rely on the graph test.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/30b2725ca56e50685946a97f27e7a5c24a65b0c3)

#### Assignment ownership

- [x] **134.03** Backend — Java, Go and Rust reject a different manager on a retained
  assignment or a different contributor on a retained entry. The existing
  transfer and removal flows keep their own authorization rules.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/b2fabada1937fce32bd04b786d4b4c01d0ab8159)

#### Profile status and affinity jobs

- [x] **134.04** Backend — All three workers preserve blocked, rejected and under-review
  moderation decisions during account status changes. The conditional write
  also checks for holds imposed after the initial read.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/761da1554d2126ff97b4f0e5da07eb24536c6796)
- [ ] **134.05** Backend — All three workers now reclaim expired leases and
  reject stale completions. A simulated interruption left only the active
  lease running and reduced the count from three to one. The follow-up
  persists the attachment revision and notification with the status write.
  Verify recovery after a real interruption and a lost delivery reply in
  the next batch.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/8487f20d672353060ee72edc3068e1f99d69036c)

#### Member list replacement

- [x] **134.06** Backend — Java now rejects duplicate user IDs and conflicting membership
  keys before saving a replacement. It reuses the same user lookup for
  validation and writes. Go and Rust already reject these conflicts.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/032ce18b7c84dd7991a6dc85ecf0995032227d8a)
- [x] **134.07** Backend — Asset synchronization now treats a removed member as inactive,
  including when no booking scope is supplied. The embedded request and
  its projection keep the deletion marker and payment history. The existing
  counter refresh uses the affected scopes. Event tickets have their own
  participation records.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/6b587d1137790282662c9da92d5f44db1898a68a)
- [x] **134.08** Backend — New participants inherit the shared booking window only.
  Two bookings for one person retain their separate payment references.
  New entries without request IDs no longer hide one another. A request
  ID belonging to another user is rejected before saving.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/6b587d1137790282662c9da92d5f44db1898a68a)
- [x] **134.09** Backend — Java now skips already deleted requests when issuing removal
  notices, as Go and Rust already did. Two successive saves after a
  removal produce a single notice.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/6b587d1137790282662c9da92d5f44db1898a68a)

#### Asset identifiers

- [x] **134.10** Backend — Two simultaneous creates for the same asset ID kept a single
  owner on all three servers. New assets use the existing unique sync key.
  Replacement checks all new IDs before removing old assets. No index
  migration or production data inspection was performed.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/21ab80d2ce19be4f3deab3e303bafe6ccf89211c)

### 2. Protect payments and booking data

#### Event synchronization

- [x] **134.11** Backend — All three servers refused an unrelated payment before creating
  the event. The original payment was unchanged. Tests cover payer, event,
  occurrence and an identical retry.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/e55e793f77601f980db2b0c8c155b698df8cfde1)
- [x] **134.12** Backend — New canonical events use a shared document ID per source.
  Concurrent creates with different owners and sync keys retained one
  owner on all three servers. Existing membership copies keep their IDs.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/375c4f9862b5c219719dc86a3f334d64e5b0fd79)

#### Booking cancellations and payment providers

- [x] **134.13** Backend — Asset booking writes validate the payment and payer before
  saving. Removing a paid request settles it once, even when the deleted
  request remains in the audit history. The simulator confirmed that
  repeating the removal did not change either payment.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/e55e793f77601f980db2b0c8c155b698df8cfde1)

- [x] **134.14** Backend — On each server the simulator released an authorization and
  returned 30 against an existing refund of 20 for a target of 50. A second
  removal kept the total at 50. Java checks resuming a saved refund.
  Live merchant payments were outside this test.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/f8144e18e4dda21dd6a7439058bcc8643f691982)

#### Asset manager changes

- [ ] **134.15** Backend — The asset stores the pending assignment and both payment
  references before changing the manager. A Java test covers a lost reply.
  Check the intermediate writes and the final provider total across all
  three implementations in the next batch.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/2c91f804075aea4f769b3678aef26ef938d43b30)

- [x] **134.16** Backend — The asset version check now precedes the role grant. A stale
  membership change can only undo its own booking write. The grant,
  author and revision must still match on revocation. Focused Java tests
  cover conflicts and delegated managers.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/f89b80a25cf2cbb23d76a15bceec1c20caa6954e)

#### Asset calendars

- [x] **134.17** Backend — Calendar ownership follows the account ID for linked
  profiles. The profile remains the actor for membership decisions.
  The focused checks cover account ownership and restricted visibility.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/498fedcac8e0f3d346b081adb67eac627e4b2a65)
- [x] **134.18** Backend — Each server recovered an interrupted booking transfer from
  pending lifecycle work. All 117 demo and 698 E2E seed requests matched
  the corresponding asset owner. No live database was inspected.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/498fedcac8e0f3d346b081adb67eac627e4b2a65)

### 3. Fix event processing and background jobs

#### Event expiry and ratings

- [x] **134.19** Backend — The expiry job no longer counts removed members as attending.
  The Java regression test checks a removed member alongside a live event
  and an invitation. Go and Rust already use the membership status.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/1432f38d78251d96504d99dc21439610871ea306)
- [x] **134.20** Backend — All three meeting upserts now select ordinary single ratings
  with a null or absent campaign ID. Both directions of the pair and the
  sync key are subject to the same restriction.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/2a161c50c4f3eeff9f75c2eefc80fcd9de8ae901)

#### Tournament results for recurring events

- [ ] **134.21** Backend — Stage notices use the occurrence's room or canonical group
  instead of a stage prefix. Legacy rows require membership of that event.
  Final scores and chat winners use the occurrence ID. Verify different
  winners across two occurrences and duplicate stage IDs in separate events.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/3ed1094999d2f769675e62596066316790e4703f)

#### Scheduled tournament advancement

- [ ] **134.22** Backend — Scheduled and organizer-triggered advancement now use the same
  stored roster. Verify room-only players and ensure that removed members
  and placeholder seats cannot advance. Viewer permissions still apply to
  the public leaderboard.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/3ed1094999d2f769675e62596066316790e4703f)

#### Background batches

- [ ] **134.23** Both products — Shared cleanup follows the indexed message ID within
  one chat and redacts quoted text after processing the source messages.
  A late reply checks the source before saving. Verify tied send times,
  concurrent replies and recovery on the template and backend.
  [Shared change](https://github.com/fssrepository/myscoutee-base/commit/f1099e7)
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/1ec541314fe56f0c35ea3e5ac5af0724981fe454)
- [ ] **134.24** Backend — Java closure and counter workers now consume a sorted MongoDB
  cursor like Go and Rust. Verify multiple batches including ineligible
  communities before the first eligible vote. Keep the 100 eligible limit.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/18ad7ada3dfd0ff9273c7fe94b0e50312d509053)

#### Integration delivery and scheduled messages

- [ ] **134.25** Backend — The native stream forwards projected insert and replacement
  data to the existing integration listener. Partial updates still read the
  current document. Hard deletes do not publish save callbacks. Check rapid
  writes and interruption. Reconnecting refreshes subscription state and
  does not guarantee replay of missing writes.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/3a00cb3763e74644ad1a720a7a200baf2a9ef578)
- [ ] **134.26** Backend — Compare seven Spring calendar cases in all three languages.
  Changes to a running campaign trigger a fresh activity check before
  further recipients are processed. Sending claims expire into UNKNOWN
  after two minutes without resending. Verify cancellation and interrupted
  delivery using an isolated provider.
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/38b123b320fb66f06c2ac5ee8a60c83d31f6db39)
- [ ] **134.27** Both products — Login alerts, session limits and Firebase test replies
  use the database catalog and the request locale. Check the English and
  absent-key fallbacks and persisted alert payloads.
  [Shared change](https://github.com/fssrepository/myscoutee-base/commit/29140f5)
  [Server change](https://github.com/fssrepository/myscoutee-server/commit/701a11616af48fb611276c85dbe16c20867e040c)

### 4. Verify service boundaries

- [ ] **134.28** Compare the native service calls with the Java contracts in
  `config/microservices/transport/bindings.json`. Check the chat device and
  inbox delivery paths and the backend-specific account cleanup steps first.
  Some native handlers still use local domain code with a shared database.
  Check behavior with a missing owner, stale sessions and distinct REAL and
  DEMO data. A successful public or session check does not exercise each
  internal API. Use isolated disposable data for account deletion.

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

- [ ] **134.29** Both products — Check Java help revision selection against the
  [1.6.0 measurements](reference/server-performance-1.6.0.md). Preserve
  group, language and legacy revision defaults when narrowing the MongoDB
  query. Compare results and latency with the same seeds and five reads.

#### Template demo profile selector

- [ ] **134.30** Trace the high KVM p95 across languages for `/auth/demo-users?limit=8`
  using the same profile count and role in monolith and KVM. The template's
  `HomeUserProfileService.queryDemoUserListItems` loads whole user documents
  before filtering. The backend uses a projection. Compare query, mapping,
  location checks and transport costs before narrowing the read. Keep ordering,
  role selection, workspace exclusions and the location flag identical.

#### Backend memory at startup

- [ ] **134.31** Compare the Go and Rust backends with the same seeded database, worker
  counts and five public reads from the [1.6.0 benchmark](reference/server-performance-1.6.0.md).
  The initial RSS samples were 57.5 and 124.7 MiB respectively. Measure live
  allocations after loading the startup caches, file-backed pages and memory
  retained by the allocator before changing any cache or pool sizes.

#### HTTP servers and frameworks

- [ ] **134.32** Compare the current Go `net/http` server and `http.ServeMux` with
  `fasthttp` in an isolated benchmark. Start with identical payloads and
  an in-memory handler. Then add routing, middleware and the same five
  application reads on identical fixtures. Keep CPU limits, GOMAXPROCS,
  keep-alive, concurrency, warmup and trial length fixed. Record throughput,
  p50, p95, p99, errors, CPU, RSS and allocations per request. Measure any
  adapter cost separately. Check streaming, cancellation, headers, timeouts
  and WebSocket behavior before considering a server change.
- [ ] **134.33** Isolate Axum's contribution to Rust memory and latency.
  Keep the release build, allocator, Tokio worker count, host and input fixed.
  Compare a minimal Hyper handler with the same response served by Axum,
  then add the application routes and middleware, pools, translation catalogs
  and workers in stages. Record idle and warmed RSS, private and shared pages,
  CPU time, throughput and p95. Compare real traffic on the same fixtures
  in both products. In KVM, separate per-service caches from framework cost.

## MSC-135 · Client dependencies and integration

Keep each change together with its affected clients, including web, mobile
and installed update tools. Check both products wherever they share the flow.
Capture the loading baseline before touching JavaScript or imports.

### JavaScript loading at sign-in and on first use

- [ ] **135.01** Both products — Apply these checks whenever code is moved into a shared
  module, a change affects other consumers, or an import, re-export or dependency
  is added or changed. Include imports in otherwise local files, package entry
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

### Update client

#### Debian updates with multiple server languages

- [ ] **135.02** Both products — Qualify upgrades from the unsuffixed Java package and
  same-language upgrades for each 1.6.0 package before enabling unattended
  updates. The current release format has one signed `myscoutee-update.json`
  with one artifact URL per release. The host checks the installed variant.
  Publishing three Debian files together would leave two variants without
  matching update metadata. Check rollback and reject a mismatched package
  before downloading it. Keep partial image updates in the registry.

### API contracts used by clients

#### Event membership and booking visibility

- [ ] **135.03** Backend — Review access to `POST /activities/events/members/summaries`.
  Java returns accepted and pending user IDs through `querySummary`. The
  controller and service for summaries lack the explicit event membership
  check used for the detailed list and sync. Check which callers need these
  IDs for private events before changing the contract.
- [ ] **135.04** Backend — Compare the individual state and contributions reads in
  `ActivitiesResourcesController` with `ActivitiesResourcesService.queryScope`.
  The scope checks `resource.assign.subject`. Verify access for participants,
  organizers, asset owners and unrelated profiles across workspaces. Confirm
  which viewer should be used to select the visible fields of an asset.
  Include the payment session ID and accepted policy IDs returned by
  `AssetsService.toRequestBookingDto` for other participants' bookings.

#### Member identifiers

- [ ] **135.05** Backend — Verify that a supplied event or slot belongs to the group,
  stage or booking being edited before using event administration rights in
  `canManageOwnerMembers`. Cover local, recurring and imported owner IDs.
  Confirm the accepted formats before changing the Java contract.

#### Article image ownership

- [ ] **135.06** Backend — Verify how the editor identifies a newly uploaded, unsaved
  image when it is removed. `IdeaPostsService.removedManagedImages` also
  accepts explicit `removedImageUrls` outside the previous article gallery.
  Check all three servers with isolated test data and a fake object store.
  An editor must not be able to delete another workspace's image. Preserve
  cleanup of the editor's own abandoned uploads and retained image sizes.

#### Event feedback targets

- [ ] **135.07** Backend — Review target validation for ordinary events in
  `FeedbackService.submit`. Mingle checks the card ID, kind and target against
  the server-generated cards before saving. For other modes that check only
  limits notification recipients. Answers and affinity tasks can still reference
  a target outside the displayed cards. Check existing clients and historical
  card identifiers before changing validation across the three implementations.

## MSC-136 · Pagination across servers and clients

Leave this work until MSC-134 and MSC-135 are complete. Address one screen
at a time. Check the HTTP and local implementations together, including
the [client load baseline](#javascript-loading-at-sign-in-and-on-first-use).

### Pagination

These observations come from the Java `v1.5.2` tags in `myscoutee-server`
and `myscoutee-template-server`. Use the recorded behavior as the comparison
baseline for each change.

- [ ] **136.01** Both products — `domain/chat/service/ChatService.java` counts matching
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

For any future client change, check HTTP and local IndexedDB behavior separately.
Verify that only the requested page is read and that opening the affected lazy
route does not pull in unrelated runtime dependencies.
