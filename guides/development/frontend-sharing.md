# MSC-139 · Angular sharing progress

Updated 2026-12-22. [Release checklist](TODO.md#msc-141--160-release)

**All 115 selected implementations use Base. The follow-up review is complete for all 40 files.** The 40 are part of the 70 reviewed at checkpoint 13. See [checkpoint 14](#checkpoint-14--final-review-of-the-40-paths) for the decisions, including the operator work across different filenames.

| Scope under `src/app` | Baseline | Now | Net change |
| --- | ---: | ---: | ---: |
| Template files | 305 | 15 | −290 |
| Backend frontend files | 1,133 | 1,014 | −119 |
| Backend TypeScript files excluding tests | 683 | 596 | −87 |
| Backend TypeScript lines excluding tests | 220,707 | 192,671 | −28,036 |

The backend retired 211 original paths and added 92, including extensions and tests. Of the original 244 matches, 206 have left the backend and two others have moved within Base. Of the 36 paths still present on both sides, 35 come from the final 40. One earlier path now contains the product’s leaderboard styles. The template retains 13 example files, registration and its integration test.

| Paths compared | Count | Same path today | Awaiting review |
| --- | ---: | ---: | ---: |
| Earlier moves, including four paths resolved before the 70-file review | 59 | 0 | 0 |
| Shared implementations | 115 | 1 | 0 |
| Additional specs | 42 | 12 | 0 |
| Additional application, configuration and data files | 28 | 23 | 0 |
| **Total** | **244** | **36** | **0** |

[Remaining matches by area](#remaining-matches-by-area) · [Checkpoints](#checkpoints) · [Component configuration review](#component-configuration-review)

## Original comparison and current ownership

The baseline is template `a90c08c`, backend frontend `c31b50ae8` (parent `0133f522d`) and Base `f013654`. The table follows the [server comparison](../../../myscoutee-base/guides/development/extraction/20261017-template-myscoutee-source-comparison.md). Counts include all tracked files under each original `src/app`, including tests, templates, styles and data. A match requires the same relative path. “Identical” compares Git blobs. “Changed” counts different contents at the same path.

“Base” counts original template paths still at the same location in Base. “Removed” counts original backend paths absent from the backend. “Retained” counts original matches still present on both sides. A path can disappear when several files move into one shared implementation. The page bootstrap, global styles and test setup are tracked separately below.

| Area | Template | Backend | Identical | Changed | Base | Removed | Retained |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Sample Card | 13 | 0 | 0 | 0 | 0 | 0 | 0 |
| activity | 0 | 117 | 0 | 0 | 0 | 0 | 0 |
| admin | 0 | 50 | 0 | 0 | 0 | 0 | 0 |
| app | 8 | 9 | 0 | 8 | 8 | 4 | 4 |
| asset | 0 | 24 | 0 | 0 | 0 | 0 | 0 |
| core/accounts | 33 | 70 | 11 | 22 | 33 | 28 | 5 |
| core/admin | 0 | 9 | 0 | 0 | 0 | 0 | 0 |
| core/chat | 15 | 21 | 5 | 10 | 15 | 13 | 2 |
| core/common | 20 | 46 | 10 | 10 | 20 | 20 | 2 |
| core/content | 2 | 48 | 0 | 2 | 2 | 2 | 0 |
| core/email | 4 | 4 | 3 | 1 | 4 | 4 | 0 |
| core/help | 13 | 16 | 0 | 12 | 13 | 10 | 2 |
| core/integrations | 7 | 10 | 1 | 6 | 7 | 6 | 1 |
| core/localization | 4 | 5 | 2 | 2 | 4 | 4 | 0 |
| core/media | 4 | 8 | 1 | 3 | 4 | 4 | 0 |
| core/notifications | 12 | 15 | 4 | 7 | 12 | 11 | 0 |
| core/operator | 18 | 18 | 1 | 4 | 12 | 4 | 1 |
| core/other | 21 | 273 | 2 | 13 | 21 | 7 | 8 |
| core/platform | 31 | 36 | 16 | 13 | 31 | 27 | 2 |
| entry | 10 | 20 | 4 | 0 | 10 | 4 | 0 |
| home | 3 | 18 | 3 | 0 | 3 | 3 | 0 |
| member | 8 | 0 | 0 | 0 | 8 | 0 | 0 |
| operator | 12 | 19 | 3 | 3 | 11 | 3 | 2 |
| profile | 14 | 34 | 5 | 9 | 14 | 11 | 3 |
| ui/components | 26 | 114 | 11 | 12 | 26 | 24 | 0 |
| ui/context | 20 | 83 | 2 | 16 | 19 | 14 | 3 |
| ui/converters | 7 | 65 | 1 | 6 | 7 | 7 | 1 |
| ui/index.ts | 0 | 1 | 0 | 0 | 0 | 0 | 0 |
| **Total** | 305 | 1133 | 85 | 159 | 284 | 210 | 36 |

## Remaining matches by area

These files contain product behavior, data or tests. The counts measure path overlap after review.

| Area | Product tests | Composition, data, styles and configuration | Total |
| --- | ---: | ---: | ---: |
| app | 2 | 2 | 4 |
| core/accounts | 4 | 1 | 5 |
| core/chat | 1 | 1 | 2 |
| core/common | 0 | 2 | 2 |
| core/help | 1 | 1 | 2 |
| core/integrations | 1 | 0 | 1 |
| core/operator | 0 | 1 | 1 |
| core/other | 0 | 8 | 8 |
| core/platform | 1 | 1 | 2 |
| operator | 0 | 2 | 2 |
| profile | 0 | 3 | 3 |
| ui/context | 1 | 2 | 3 |
| ui/converters | 1 | 0 | 1 |
| **Total** | 12 | 24 | 36 |

## Checkpoints

| Area | State | Evidence or next check |
| --- | --- | --- |
| Default application, global styles and test setup | Moved | Base partial compilation and 667 tests passed |
| Template | Verified locally | npm tarball, 7 tests including 2 new integration checks, 83 script and call checks, production build |
| Backend | Verified locally | 1,345 tests across 218 spec files, 104 Node checks, fifteen compiled application scripts, TypeScript verification and production build passed. |
| Components | All 10 groups verified | [Checkpoint 31](#checkpoint-31--components-review-complete) at `3536f4a` passed 295 specs across 54 files. Base and both clients consume the same unpublished `1.6.0-snapshot`. |
| Server-driven signaling E2E | Not verified | The server fixture was unavailable. The Node counts above cover independent tests only. |
| [Frontend assets (139.02)](#frontend-assets-and-mobile-packaging) | Verified locally | Both production and Pages builds passed. The template ships no profile images. Both apps install the same eight branding files from Base. |
| [Mobile packaging and template APK (139.03)](#msc-13903--standalone-angular-and-mobile-builds) | Verified | Both frontends built independently using the Base mobile package. |
| [Matrix builds (139.04)](#msc-13904--matrix-verification) | Verified | Local checks, GitHub Actions and GitLab CI passed. Production publication belongs to MSC-141. |
| [Final checks (139.05)](#msc-13905--browser-and-android-verification) | Verified locally | Both apps passed desktop and mobile browser checks and Android demo sign-in, permissions and direct APK updates. See the [1.6.0 phone check](releases/v1.6.0.md#android) for the deployed version. |
| [Dating Lite on Go (139.06)](#msc-13906--dating-lite-on-go) | Verified locally | Scheduling, matching, account and chat checks passed. The system welcome message now contributes to unread counts once. |

Local checkpoint 1 uses Base `4aeba86` and template `a564180`. The tarball SHA-1 is `f09744c5786bd8771ff57f10f6dde282da022b70`.

Local checkpoint 2 uses Base `f6be140`, template `78fa0fd`, backend frontend `a8f56b7a0` and CI `ae94e16` (71 checks passed). Both applications used the local Angular tarball with SHA-1 `b898c691240fefc0a2757ef470d86109438e7085`.

Local checkpoint 3 uses Base `bfb1f37`, template `e29a45e` and backend frontend `6035006f2`. The tarball SHA-1 is `65807402854da5aebe4958e7b2bc4cf059e130ee`.

The 19 paths include login, shared styles, calls, guide and request state, storage and contracts. Product publishing and affiliate fields extend the shared types. The separate public guide uses landing content in the backend and the default help service in the template. The dating-specific guide options moved to their own file outside the 115 paths.

Local checkpoint 4 uses Base `7670051`, template `5de33eb` and backend frontend `44d7749c1`. The tarball SHA-1 is `0ce8f2f38ea60910d449e6ced5d2b302e73a5586`.

Both clients use the same local, public HTTP and authenticated HTTP import logic. The backend adds service registrations, selects public popups and supplies workspace warmup. Operator email configuration and notification routes use the application’s existing adapters. Two new Base specs cover concurrent public entry loading and retry after a failed import.

Local checkpoint 5 uses Base `b81ba81`, template `eb15d60` and backend frontend `d2af89438`. The tarball SHA-1 is `38435f38e7a9f8517c220d3d581aba99aa1869cd`.

Nine original paths now use the shared notification center, row conversion, counter updates, local queries, role dispatch and seeding. Workspace actions, profile mapping and community counters remain in the backend. Its production TypeScript shrank by 1,715 lines since checkpoint 4. Two new specs verify that reading twice changes member attention once and that a late read response cannot update a different account. All 584 Base, 7 template and 1,823 backend tests passed alongside both production builds, the backend type check and 185 independent Node checks.

Local checkpoint 6 uses Base `8ed5291`, template `65a9a94` and backend frontend `47f1eb1e2`. Both lockfiles match the local tarball with SHA-1 `8e376305fd94eee9b72075270a49dabe2682862d`.

Eleven more original paths now use the shared document viewer, consent logic, revision conversion and help reader. The backend adds workspace selection, editing operations and language-specific content. Its production TypeScript shrank by 1,784 lines since checkpoint 5. The new workspace spec covers late editor responses, shared viewer state and retention of the website privacy policy. All 584 Base, 7 template and 1,824 backend specs passed, along with TypeScript, both production builds and the 185 independent Node checks. Angular reported the same initial totals as at checkpoint 4 (50.33 kB template, 321.02 kB backend) and the same backend warnings. These build totals exclude lazy requests.

Local checkpoint 7 uses Base `75fc372`, template `0fe566d` and backend frontend `cae16cb4e`. Both lockfiles match the local tarball with SHA-1 `1d05719be45573d0170e90f0d8562a9c9c26f7c2`.

Eleven more paths now use the shared profile, privacy and integration settings. The backend adds reporting, feedback, partner invitations and workspace navigation. Two new Base specs check MCP authorization for both applications. Two workspace specs cover privacy enforcement and reporting context. All 586 Base, 7 template and 1,826 backend specs passed, along with TypeScript, both production builds and the 185 independent Node checks.

Local checkpoint 8 uses Base `9bbf567`, template `755d660` and backend frontend `61f4b71f8`. Both lockfiles match the local tarball with SHA-1 `14d5bebd9a9a866b7a5226c9595e6decbb6b107c`.

Twenty-two more paths share chat mapping, emoji menus, demo sign-in, startup progress, deployment configuration, local data, profile headers and guide controls. The backend retains its event attachments, payments, workspace selection, setup launcher and extra startup stages. Production TypeScript in the backend shrank by 2,679 lines since checkpoint 7.

Compared with checkpoint 7, all 162 emoji items in each client and the backend’s 21 boot and five session stages matched. In both production manifests the demo selector, document viewer and Firebase login popup share a lazy chunk. Firebase authentication loads separately. The initial totals are 50.33 kB for the template and 320.97 kB for the backend.

All 589 Base, 7 template and 1,828 backend specs passed, along with TypeScript, both production builds and 187 independent Node checks. Nine additional scripts exercised the compiled backend frontend in isolation. Their fixtures now use the registered adapters, current attachment tables, popup-owned chat loading and existing workspace counters. The Park Court fixture runs inside its seeded voting window. These checks cover isolated behavior. Live server and device flows remain unverified.

Local checkpoint 9 uses Base `d234d69`, template `6883b4d` and backend frontend `b810cc20f`. Both lockfiles match the local tarball with SHA-1 `87e0f6d49ba989c688347726e7bcd48c44be9610`.

Fourteen paths now share chat transport and HTTP responses, media uploads, profile and contact records, integration settings, constants and user and operator contracts. Both clients use the same chat connection, message handling and reconnect logic. The backend adds event navigation, metrics, attachment types, voice clips, documents, partner data and payments. Its production TypeScript shrank by 2,650 lines since checkpoint 8. Two additional spec files account for the increase in total file count.

The before-and-after checks matched 135 HTTP chat conversion results per application, 11 media URLs and the fields and default values of new profiles (22 template fields and 34 backend fields). All 590 Base, 7 template and 1,831 backend specs passed, along with TypeScript, both production builds and 187 independent Node checks. The initial bundle sizes remained 50.33 kB for the template and 320.97 kB for the backend before compression. The client tests run with the local Angular package. There was no registry release, server-driven signaling test or native device test.

Local checkpoint 10 uses Base `596bb2a`, template `133d6c7` and backend frontend `f096a4177`. The two lockfiles pin the same local Base tarball with SHA-1 `cfee6335fadb037d59f811f2ae88a884ddad3d3f`.

Six original account paths now share profile state, repository lookups, location tracking, account actions and the HTTP and local adapters. Workspace code retains group identity, profile cloning, authenticated tracking, account extensions and offline lookup. Backend production TypeScript dropped by 1,236 more lines. Two new Base specs check timeout, rejection and cancellation through the logout flow. All 592 Base, 7 template and 1,831 backend specs passed, plus 187 independent Node checks, TypeScript, both production builds and the compiled runtime checks. Initial bundle sizes stayed at 50.33 kB and 320.97 kB.

Local checkpoint 11 uses Base `ba7b56d`, template `a015a24` and backend frontend `18f0511de`. The two lockfiles pin the local package with SHA-1 `73f07177bde046404d80b5426b06c48e06255a43`.

Six more paths share persistence, help seeding, consent, chat records, local conversations and chat counters. The two app-context helper files had different responsibilities. Backend profile helpers now share the same chat counter conversion as HTTP and local adapters, with a stricter numeric check for UI state. All 592 Base, 7 template and 1,832 backend specs passed, plus 187 independent Node checks, both builds, fourteen compiled scripts and the early call check. Two older Community scripts needed the current adapter registry, stored counters and fixtures. The version check now exercises an offer edit, consistent with the distinction between editor snapshots and lifecycle actions in `3a2f81245`.

### Checkpoint 12 · All 115 selected paths shared

Base `89bc7b1`, template `f9e924f`, backend frontend `ff18fb2ae` and CI `6c1346e`. Both locks match the [local npm package](../../../myscoutee-base/frontend/angular/README.md) with SHA-1 `867b3c79cb029980fce1c65a13db13daa2116466`. The package has not been published. On a clean machine, build and cache the matching tarball before installing the clients.

| Last batch | Paths | Shared implementation | Backend extension |
| --- | ---: | --- | --- |
| Startup and setup | 6 | Navigation, session restore, avatar handoff, setup switches and styles | Lazy side menu and payment overlays |
| Integration settings | 3 | One API/MCP popup, save, copy and close flow | Partner summary, client download, documentation, currency and revenue |
| Operator state | 1 | Deployment updates, TLS, configuration, validation and error handling | Registration, ownership, payment settings and revenue |

Both production builds and the backend TypeScript check passed. The initial bundles measured 50.33 kB for the template and 321.00 kB for the backend. The two apps agreed on package integrity and lazy entry boundaries. The setup guide and its English and Hungarian catalogs match all three template seed sets. Existing installations and the browser setup scenario were not run.

The Angular suites now run 624 Base, 7 template and 1,738 backend tests. Shared setup and push coverage runs in the owning package. The backend still tests its login integration, profile writes, projected partner controls and admin view. All 187 independent Node checks, fourteen compiled backend frontend checks and the early call signal case passed.

### Checkpoint 13 · Matching tests and product files

Base `db710e6`, template `47127ca` and backend frontend `7ba184c1f`. The two locks use the same local `1.6.0-angular` tarball, SHA-1 `8b09ee606db6f5441f99395ba8b1ff645fbee2ab`.

| Initial paths | Left in the backend at the same path | Decision |
| --- | ---: | --- |
| 42 specs | 13 | Move common cases to the owner. Keep client startup, routes, account hydration, local seeds and repositories, setup entry and notification projections. Narrow separate specs to workspace behavior such as group location writes, payment and operator registration. |
| 28 other files | 27 | Share the chat row. Keep the 3 app entry files, 5 operator and profile files, 3 transport maps, 3 popup and provider files, 7 seed files, 6 data, contract, export and documentation files. Shared concerns inside these files are reviewed separately. |

Compared both source histories for all 70 paths. The original profile controls in `db4efd341` and template `c035767` selected the same statuses. A single menu now provides the radio choices, current status, icon, palette and typed selection to both editors. Both clients use the same overlay initialization, translation, profile and branding providers. Workspace service aliases supply the product extensions.

Chat sender resolution, member counts, avatars and unread scoring match the original `f08324273` implementation. The workspace extends it for group context, support actions and system senders. Both clients use the same ordering filter type and operator deployment state. The product extends the latter with registry and payment data.

Local verification passed for 638 Base, 7 template and 1,375 backend Angular tests, 187 Node checks, TypeScript, both production builds and the compiled runtime checks. Initial bundles measured 50.33 kB and 320.97 kB. A device run and existing server data remain separate checks.

### Checkpoint 14 · Final review of the 40 paths

The history comparison covers all 244 original matches in both Git histories. The 40 paths below are the 13 tests and 27 other files left at checkpoint 13. Three paths left the backend (`shared/core/README.md`, `app.html` and `app-startup.spec.ts`). Base absorbed the operator page template and the popup group file into their shared owners.

| Reviewed group | Files | Shared code and reason for keeping product code |
| --- | ---: | --- |
| Core README, application configuration, HTML and routes | 4 | Base initializes the app, restores the session, registers common interceptors, mounts the shell and builds document routes. The workspace adds its landing preload, route guards, setup and payment overlays. The role and redirect cases follow `3978a61`, `0cc3f30`, `2157c20` and `2d555af`. |
| Operator page and profile editor | 5 | One operator home hosts the workspace leaderboard. One editor body hosts profile form fields and actions. The workspace retains Lite, affiliate, calendar, experience and image features. |
| HTTP, HTTP entry and local transport maps | 3 | Share the common bindings. Keep the workspace's landing, payment, help, media and registry adapters. The entry group loads independently from the full workspace. |
| Static data, activity contracts and two export lists | 4 | Share integration options, colors and the activity filter. The product supplies its own catalog, domain types and exports. Template `4246faf` describes the example list. Product `d9e2a1c` preserves stored profile values. |
| Help builder, deployment configuration, guide fields and role notifications | 4 | Share document labels, language resolution, persistence and notification delivery. Keep deployment identity and guide IDs tied to the actual controls. The workspace added the setup launcher in `d937673` and role events in `dd84427`. Template `c035767` has the member menu and the operator release notice. |
| User and chat seeding, demo bootstrap and operator entity | 4 | Share user merging, message upserts, attachments, counters, concurrent seed preparation, retry and update state. Keep product account migrations, events, group data, registry fields and separate role stages from `70206d3` and `92f658a`. |
| Popup loading, grouping and UI providers | 3 | One startup manifest builder and four shared lazy imports. Preserve product-only dialogs and service bindings. Both Angular upgrades (`70206d3` and `fb6f968`) group public dialogs, with a template-specific profile host in `2d555af`. |
| Startup, configuration and routing specs | 3 | Run shared startup cases in Base. Retain product landing, profile, conflicting-role and rejected-navigation checks. |
| Base, HTTP and local account service specs, user, chat and integration repository specs | 6 | Keep group and partition isolation, workspace profile writes, contacts, events, campaigns and affiliate payments. Common account actions and API behavior run in Base. |
| Static data, help query, setup and notification conversion specs | 4 | Retain translated workspace catalogs, legacy records, setup from the product entry page, notification destinations and counters. Base owns the shared revision rules and permission checks. |
| **Total** | **40** | **35 retained paths, 0 awaiting review** |

The earlier `operator-page.component.scss` path reappears in the backend because the leaderboard styling now lives with the leaderboard instead of shipping in Base. Both pages use the same frame and home component. The default page retains its two-action layout. This is the one additional physical match in the 115-file group.

The different-name comparison found 26 matching HTTP methods across operator updates and configuration. Base now owns these, their wire types, local equivalents, configuration controls, update actions, progress display and formatting. The workspace adds registration, payment fields and audit entries. The template loads the cached update on opening its popup. The product reads the snapshot preloaded by its page. The shared consent service also checks the active privacy revision for the workspace side menu.

Base `32d0c51`, template `0d5f8c7` and backend frontend `099b6ef92`. The two lockfiles pin the same local `1.6.0-angular` package, SHA-1 `6e19edd4a78d8e42029da013d338b38f946e6ae2`. The package remains unpublished. [Build and cache the tarball](../../../myscoutee-base/frontend/angular/README.md) before installing from a clean checkout.

| Verification | Result |
| --- | --- |
| Angular | 667 Base, 7 template and 1,345 workspace tests passed across 290 files. |
| Build and startup | Base partial compilation, backend TypeScript, both production builds and the backend local build passed. Initial bundles measured 50.33 kB for the template and 320.96 kB for the workspace. Both manifests kept the entry dialogs lazy and the authentication SDK separate. |
| Script checks | 83 template and 104 backend Node checks, fourteen compiled backend checks and the early call signal case passed. |
| Remaining checks | Live server signaling, installed data, headless web flows and native device checks remain separate. |

## Review of behavior across revisions

The original 115-path count tracks code ownership. Record the evidence for behavioral decisions independently, including older extractions. Use historical paths in `myscoutee-frontend` and `myscoutee-template-frontend` before the move into Base.

| Area | Evidence | Decision and verification |
| --- | --- | --- |
| Firebase sign-in | Template `c035767` retained explicit reloads. Backend `d93767364` removed the redundant account lookups after SDK initialization and email sign-in. | Both clients now use the SDK result. The shared suite covers verification, native credentials, repeated restores, stale profiles and initialization failures. |
| Permission controls | MSC-124 `d93767364` introduced immediate writes per switch. [MSC-125 release notes](releases/v1.4.4.md) confirm removal of Update. Template `2d555af` adopted saved coordinates but kept the button. | One implementation. Tested notification-only writes, login gating, feedback, timer cancellation and saved coordinates. Updated guide content and the template E2E selectors. |
| Local help hydration | Backend `f8d4094a0` and `96ea22af1` merge in-memory consents before publishing the hydrated tables. Template `6dbc52d` had the helper without the call. | Shared merge. A delayed IndexedDB test retains both saved and in-memory consent and guide records. |
| Local integration settings | The product added tokens in `a83a66288` and access packs in `00f19ffdf`. Template `c035767` already excluded tokens from profile data. | Both mappers now exclude tokens and access rights. Tests retain the stored records through a profile edit and prevent restoring revoked tokens through an older copy. |
| Demo location | [MSC-124](releases/v1.4.3.md) protects demo coordinates. Template `c035767` predates the fix. | Shared eligibility checks use the sample coordinates only. The visitor's permission watch runs only in an authenticated session. Explicit saves in settings remain possible. |
| Entry and avatar progress | [MSC-125](releases/v1.4.4.md) and `2f1ac97f6` added the HTTP handoff. | Shared navigation retains the selector until activation. Tested local and HTTP entry and cancellation. |
| Bootstrap captions | MSC-126 `d9e2a1c84` added the translated fallback. Template `4246faf` omitted that key. | One progress service. The workspace supplies the extra stages. Both applications have the English and Hungarian key. |
| Operator | `dbccab5c6` cleared TLS test feedback on close. `92cd7e65d` implements payment registration. | Both clients clear test feedback on close. Payment validation and credential handling stay with the payment service. |
| Role-specific integrations | `bdff0ab4f` and `621c8978d` added partner features and access packs. The [template source inventory](../../../myscoutee-template/config/upstream-sources.json) excludes partner content. | Both clients mount the same popup on demand. The backend projects partner content. Specs cover the member and admin cases. |
| Product features | `96ea22af1` introduced Work and Community, `e752728c9` includes group isolation and `cb1ef19ab` changed profile switching. The original template inventory omits those domains. | Retained workspace account lookup, community counters, event attachments and reporting. The notification and chat tests exercise the common flow and workspace extensions. |

## Component configuration review

**139.01 completed.** The review covered all ten groups in `myscoutee-components`. This inventory is separate from the file counts above. At `99c7aa8`, `src/lib` contains 39 component files in 14 directories and 40 spec files. The review included all six `src/*-api.ts` entry points, their callers and the supporting code below.

The local components checkpoint `99c7aa8` combined form path lookup, menu placement, card actions and confirmation options. All 234 specs passed. At that checkpoint both clients consumed the published 1.5.1 package.

### Card actions and placement

Checkpoint 16 uses components `d05cce1`, Base `f5ba665`, template `6b3eef3` and backend frontend `f52cd5364`. All 239 package, 667 Base, 7 template and 1,345 backend frontend specs passed. Both production builds, 187 Node checks, 14 compiled checks, the early signaling case and lazy startup checks passed.

For a fresh local build, first run `npm ci`, `npm run build` and `npm run prepare:release` in the components checkout. Pack the resulting `dist` directory with `npm pack --ignore-scripts` from inside it. Add the tarball to the local npm cache, then [build and cache Base](../../../myscoutee-base/frontend/angular/README.md) before installing the clients. The unpublished components `1.6.0-snapshot` and Base `1.6.0-angular` SHA-1 values are `956f4c6884b608d0a4c1d1025f943ba4ac14649e` and `ef997b44b5ba2fb74a952e90431cc1683d2a7b46`. All three locks agree on components and both app locks agree on Base.

| Production output | Checkpoint 15 JS and CSS bytes | Checkpoint 16 JS and CSS bytes | Change | Initial bundle |
| --- | ---: | ---: | ---: | ---: |
| Backend frontend | 15,017,811 | 14,998,976 | −18,835 | 320.96 kB |
| Template | 3,381,871 | 3,372,758 | −9,113 | 50.33 kB |

Counts include every top-level JS and CSS file in the production directory, including lazy chunks and the service worker. Both builds used their respective local components package. Initial sizes remained unchanged. These measurements do not measure render time.

The original card panel in `6128bf11b` had to keep buttons alive between pointer down and click. `e8aab6ef1` introduced external requests and `edbaf0865` added detached triggers. The list introduced its own scoped outlet in `0af8d8655`. Some application popups still owned another outlet. The template already used a list for notification actions in `c035767`.

| History | Behavior to preserve | Result |
| --- | --- | --- |
| Frontend `92cd7e65d` | Payment actions above nested popups and below confirmation dialogs | The payment card uses the same list trigger as other cards. Expired and reconnect buttons still expose their status. |
| Frontend `96ea22af1`, components `65f5283` | Use popup width and viewport height. Track the button while the list scrolls. | At 380 px the old panel was 448 px wide and crossed the right edge by 76 px. Chrome now measures 364 px, with 8 px on each side. Scrolling the card by 50 px moves the panel by 50 px. |
| Frontend `66dd0ef91` and `96ea22af1` | Rating pagination remains usable independently of transient actions. | One action outlet per list. The persistent rating bar has its own controlled outlet only when configured. |
| Frontend `54f232e55` and `3ca823437` | Preserve event, idea, asset, resource and photo actions, including the selected photo. | Six popup-level outlets removed. Selection flows through the containing list. Separate overlays and footer actions still emit card events. |

Chrome exercised real packaged popup, list and card components in isolation with multiple rows at 1280 and 390 px. The five cases cover desktop, mobile, narrow popup, changing rows, pointer down and click, keyboard open and Escape. The package checks the 760/761 px boundary. The full application and native checks remain in 139.05.

### Menu groups and form selections

History explains the duplicate inputs. In `myscoutee-frontend`, `26ab0b05b` added groups while keeping the old field. The reader in `87da35280` accepted either spelling. The form trigger acquired its own traversal in `9609bd655`. The template (`c035767`) still used the older field. Components inherited both paths in `7c6fd78`.

Grouped content now uses `model.groups` throughout. The member menu, admin menus, activity filters, side menu, tournament actions, community votes and chat controls use that field. Ungrouped actions use `items`. Menu selection and the form summary use `model.valueKey` for object identity. Grouped actions retain their palette and live labels, and repeated references count once.

Checkpoint 15 uses components `33cdc36`, Base `fa4bef6`, template `269877b` and backend frontend `ea658ab08`. Both locks use the same local Base tarball, SHA-1 `0abdf07164faa2fcee2a6146b50449584fc7ff38`. [Build and cache it](../../../myscoutee-base/frontend/angular/README.md) before an offline installation. Neither package was published.

All 239 library specs passed. The packed components passed nine public type checks, 667 Base specs, 7 template specs, 1,345 backend frontend specs, 14 compiled application checks and the early call signal case. The compiled checks used the versioned server JSON fixtures. With published components 1.5.1, the template passed 7 specs, the backend passed 86 targeted specs and the two apps passed 187 independent Node tests. Both package combinations passed production builds, lazy startup and authentication chunk checks.

The Angular template parser found these static call sites at checkpoint 6. The scan covers external HTML and literal inline component templates in the three `src/app` trees and the library's `src/lib`. Specs are excluded. Counts refer to element occurrences. Dynamic configuration objects and the values supplied at runtime still require review.

| Source | Templates | `app-menu` | Both `items` and `model` | `app-smart-list` | `loadPage` | `loaders` |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Base | 23 | 37 | 21 | 6 | 6 | 0 |
| Template | 1 | 0 | 0 | 1 | 1 | 0 |
| Backend frontend | 108 | 84 | 11 | 53 | 51 | 2 |
| Components | 39 | 22 | 11 | 1 | 1 | 0 |
| **Total** | **171** | **143** | **43** | **61** | **59** | **2** |

The Base entry page keeps action sizing and the live Explore action in one menu configuration. The backend event members popup and asset member picker migrated from loader maps to `loadPage`.

| Area under `src/lib` | State | Evidence |
| --- | --- | --- |
| `menu`, `popup`, `floating-launcher` | Verified | The only grouped menu input is `model.groups`. Popups, dispatch and FormFlow share option resolution. Guide IDs, counters and selection use one traversal. List and popup actions use one outlet per scope. The viewport check is shared. Local and outlet buttons inherit one trigger presentation. A drag position enables long press on launchers. |
| `form/flow` and `foundation/forms` | Verified | Required counts, readiness, navigation and save use one view. Edits refresh related paths and custom controls. Header toggles, action menus, linked fields, date defaults, loading, saving and delayed scrolling passed. |
| `date-input`, `foundation/date` and form date controls | Verified | FormFlow and popup controls use the date model. See [date fields and menu animation](#date-fields-and-menu-animation) for the migrated callers, precision, bounds and tests. |
| `form/inputs` | Verified | See [form and list checks](#form-and-list-checks). Slot schedules preserve explicit read-only state. Route editing uses the value accessor for disabled state. Link actions and route drafts update on changes. Map actions use one set of stops. |
| `smart-list` and `foundation/list` | Verified | All 64 lists use `loadPage` and place live filters, grouping, sorting and view selection in `query`. Presentation changes keep the current request. The mode controls the page size. The calendar card owns the weekday and hour defaults. |
| `smart-list/card` | Verified | All action menus use the scoped outlet. Image cards take one card and share menu configuration with text cards. Text cards accept badge, status and selection models. Rating badges use one action. Payment menu visibility follows the available actions. |
| `dialog`, `prompt` and `stores/overlay` | Verified | One dialog binding selects the local callbacks. Only the global host uses store callbacks. The guide determines visibility from the placed card. The prompt takes a nullable model. Local specs cover busy, error, close, focus and navigation. |
| `image-carousel`, `image-gallery`, `stores/media` and `foundation/media` | Verified | The gallery and carousel share one presentation setting. Cover replacement, editing, read-only details and upload identity are verified. Compact single slots follow the available space and keep their aspect ratio even with no parent height. |
| `accordion`, `copy-link`, `deployment-brand` and `indicator` | Verified | The list owns the shared outlet with and without a row icon. Branding uses the live provider. Clipboard feedback follows the enabled value. Progress uses a single 0–100 SVG scale. |
| `directives`, `pipes`, `scheduler` and remaining `foundation` utilities | Verified | Specs cover translation changes, counter limits, lazy images, visibility, polling and task scheduling. The visibility directive ignores queued callbacks from replaced observers. List and menu sliders use the same progress bounds. |

The checkpoints below record decisions and client checks. The [rendering review](#msc-14205--rendering-review) records the app-specific template measurements.

### Styles across all component groups

Checkpoint 17 uses components `cca201e`, Base `ee60794`, template `db75e87` and backend frontend `63f28a1d7`. All 2,258 Angular specs, both production builds, 187 Node checks, 14 compiled checks, early signaling and lazy startup checks passed.

| Source | SCSS files | Lines at 16 | Lines at 17 | Files using `::ng-deep` at 17 |
| --- | ---: | ---: | ---: | ---: |
| Components | 46 | 19,713 | 19,713 | 8 |
| Base | 34 | 4,892 | 4,950 | 3 |
| Template | 1 | 15 | 15 | 0 |
| Backend frontend | 83 | 34,399 | 30,190 | 19 |

The scan includes indented blocks inside mixins in both revisions. It counts matching single-line selectors starting with a class, pseudo-class or ID and identical declarations with at least three semicolons. Blocks containing nested rules are excluded. Repeated pairs across files fell from 258 to 61. The Base and backend subset fell from 124 to 13. Review the remaining pairs in their media, cascade and markup context.

| Evidence | Decision | Check |
| --- | --- | --- |
| Template frontend `fb6f968`, `4665561`, backend frontend `edbaf0865`, `592d15506`, `6128bf11b` | Base supplies chat, navigation and operator configuration styles. Ticket code and scanner share the backend identity styles. | Identical compiled CSS for all eight consumers, including rule order. |
| Backend frontend `6128bf11b`, `54f232e55`, `2b12f1905`, `592d15506`, `bfb6a32b9` | Removed styles for markup moved into children or retired in home, resources, event editors, activities, reports and profile. | 379 rules removed in seven parents. No new compiled rules in those parents. Chrome compared nine elements in each of the compiled filter and asset popups at 1280 and 390 px, including their first and settled dimensions. |
| Backend frontend `edbaf0865`, `794570847`, `96ea22af1` | Use the same placement for host and panel. The compiled check mounts the actual controlled outlet. | In Chrome the number of popup bounds reads per opening fell from 7 to 1 for payment and 11 to 1 for info. A 50 px scroll took 6 reads in both cases, previously 48 and 75. These counts measure DOM reads only. |

| Production JS and CSS | Checkpoint 16 bytes | Checkpoint 17 bytes | Change | Initial bundle |
| --- | ---: | ---: | ---: | ---: |
| Backend frontend | 14,998,976 | 14,929,298 | −69,678 | 320.96 kB |
| Template | 3,372,758 | 3,371,788 | −970 | 50.33 kB |

Both revisions placed the menu correctly at 760 and 761 px. Frame sampling found that switching between the two layouts restarted the entry animation and briefly hid an already open panel. Checkpoint 18 fixed the restart.

### Date fields and menu animation

Checkpoint 18 uses components `e04d472`, Base `f52ba69`, template `c617ab6` and backend frontend `a3f4eb012`. All 243 components, 667 Base, 7 template and 1,345 backend specs passed, along with both production builds, the 187 Node checks, 14 compiled checks, early signaling and lazy startup checks.

| Evidence | Decision | Verification |
| --- | --- | --- |
| Frontend `9609bd655` moved the date badge into the input. The profile converter still passed the previous form option. | Use `config.model.meta`. The date, location and link controls share one model reader. | Real profile configuration in compiled Angular at 390 and 1280 px. The initial date and sign appear together. Editing on blur changes both and preserves the independent time value. |
| Frontend `794570847` added a second way to enable time. The deadline and job editor callers repeated existing settings. | `precision` selects date or minute for input and output. `mode: 'time'` remains the clock field. `timeOpenOnClick` controls opening only. Date and time formatting now share the local calendar and clock functions. | Four additional local specs cover metadata, time labels, minute and second formats, range bounds and emitted values. Existing popup tests exercise header and both toolbar positions. |
| Frontend `edbaf0865`, `87da35280` and components `608158d` used distinct animation names. | One animation with the original transforms and durations. An open menu keeps its timeline across layout changes. | In Chrome the earlier panel disappeared for one or two samples on each crossover. All 457 samples across five cases after first visibility were visible, with one panel, correct layout and no opacity restart. The largest sample gap was 44.2 ms. |

The production JS and CSS totals are 14,927,328 bytes for backend and 3,370,420 for template, down 1,970 and 1,368 from checkpoint 17. Initial bundles remain 320.96 kB and 50.33 kB. Components now have 19,694 SCSS lines. The repeated rule counts are unchanged.

### Mobile layout and row menus

Checkpoint 19 uses components `48f0150`, Base `4f85b77`, template `61e49a6` and backend frontend `700a10606`. The four Angular suites passed 245, 667, 7 and 1,345 specs respectively. Both production builds, the 187 Node checks, 14 compiled checks, early signaling, public types and startup budgets passed.

Use desktop defaults and `@include ui.mobile` for overrides. In Angular use `isMobileViewport()` for a width check or `MOBILE_VIEWPORT_QUERY` for a media listener. The package checks that the Sass and TypeScript queries agree. Run `node tests/e2e/functional/ui/audit-media-breakpoints.mjs` to check the application and its standalone assets. Container queries still measure available space, for example inside a timeline card.

| History | Result | Check |
| --- | --- | --- |
| Frontend `bfb6a32b9`, `9609bd655` and `db4efd341`, template `c035767`, components `3653a11` | All viewport selectors use a single direction through 760 CSS pixels. Remove the configurable menu breakpoint and the desktop menu class. Share mobile operator styles in Base and the media editor styles across three backend forms. | AOT styles in Chrome matched the earlier header, volume, popup, event list and card layout measurements at nine viewport steps. |
| Frontend `644556943`, `2b12f1905` and `3c152e6ec` | A row emits a menu request with the card identity. Text cards use the same scoped dispatcher as image cards. Action buttons stay in place on hover. | Twelve row and text card cases with 36 items per list at 390, 760, 761, 820, 900 and 1280 px. Switching rows, selection, keyboard dismissal, narrow popup placement and scrolling passed. |
| Frontend `3ca823437`, `cb1ef19ab`, `54f232e55` and `2195041de` | The carousel uses one slot per mobile page and four per desktop page. Slideshows still show one image. The standalone admin canvas uses its panel query for badge size and minimum camera distances. | Carousel slot counts verified on resize. The canvas rendered in Chrome with a local two-member fixture through nine viewport steps. |

A queued callback briefly saw a new viewport width with the old menu class. A second measurement sampled after layout and before paint. Across 1,385 samples of the four card menus, no panel disappeared, restarted its fade or showed the wrong layout. The longest interval was 30.4 ms. These isolated Chrome checks cover the changed surfaces. Full user journeys remain in 139.05.

| Production JS and CSS | Checkpoint 18 bytes | Checkpoint 19 bytes | Change | Initial bundle |
| --- | ---: | ---: | ---: | ---: |
| Backend frontend | 14,927,328 | 14,919,883 | −7,445 | 320.96 kB |
| Template | 3,370,420 | 3,364,591 | −5,829 | 50.33 kB |

### List queries and card menus

Checkpoint 20 uses components `4a40dcf`, Base `02b48ad`, template `b004ab3` and backend frontend `674be13b4`. All 248, 667, 7 and 1,345 Angular specs passed, along with both production builds, 187 Node checks, 14 compiled checks, early signaling, public types and startup budgets.

| History | Result | Check |
| --- | --- | --- |
| Frontend `6128bf11b`, `e8aab6ef1`, `2b12f1905`, template `c035767` and components `7c6fd78` | All 64 list bindings supply one loader. Remove the per-view map, view loader override and separate query inputs. Keep the static default view when the live query omits a selection. | Chrome at 390, 760, 761 and 1280 px switched from day to distance, week, month and back to day. Checked filters, page restart and calendar ranges. |
| Frontend `bfb6a32b9`, `644556943`, `cd7208e20`, `96ea22af1` and components `3653a11` | Move the image card's 13 inputs into `card`. Resolve the image once per changed input. Text cards use the same menu model. Keep media actions distinct from menu selection. | Twelve image and text card cases with 36 rows across six widths. Chrome checked the selected row, keyboard, media actions and popup position. All 690 samples before paint kept the correct menu layout. The longest interval was 28.8 ms. |

Production JS and CSS fell by 4,808 bytes to 14,915,075 in backend and by 3,455 bytes to 3,361,136 in template. Initial bundles stayed at 320.96 kB and 50.33 kB. Compiled layout, card styles, date editing and asset popup checks passed in Chrome.

### List presentation and pagination

Checkpoint 21 uses components `5641abe`, Base `d40b1ee`, template `d698cd2` and backend frontend `42a2af353`. Angular suites passed 250, 667, 7 and 1,345 specs. Both production builds, the 187 Node checks, 14 compiled checks, group snapping, early signaling, public types and startup budgets passed.

| History | Result | Check |
| --- | --- | --- |
| Frontend `54f232e55`, `558a7beb0`, `6128bf11b` and components `7c6fd78` | Keep `[presentation]` as the only fullscreen switch. Remove seven redundant settings, 24 explicit no-snap defaults, 16 stack defaults, four empty footer heights and four default scroll configurations. | Chrome switched to fullscreen and back at 390, 760, 761 and 1280 px. No extra request and no missing row in 120 samples, at most 17 ms apart within each mode. |
| Frontend `d9e2a1c84`, `f08324273`, template `4246faf` and `c035767` | Nine view arrays repeated modes and unused display text. Four lists need distinct sizes by mode. The rest keep a fixed page size. Every caller used a single initial request. Keep the first page size, mobile cap and sorting defaults. | Specs cover five view keys. Chrome verified six items per mobile request, 40 on the desktop first page, 14 in a week and 42 in a month with the availability settings. |

Production JS and CSS totaled 14,912,440 bytes in backend and 3,359,941 in template, down 2,635 and 1,195 bytes. Initial bundles stayed at 320.96 kB and 50.33 kB.

### Calendar and gallery controls

Checkpoint 22 uses components `195e5d4`, Base `9c397ec`, template `e17c7fb` and backend frontend `a1519cff9`. Angular suites passed 253, 667, 7 and 1,345 specs. Both production builds, the 187 Node checks, 14 compiled checks, early signaling, public types and startup budgets passed.

| History | Result | Check |
| --- | --- | --- |
| Frontend `9609bd655`, `2b12f1905`, `644556943`, template `c035767` and components `7c6fd78` | The single page card selector covers calendar and timeline. Weekday labels and hours are computed when the model changes. Remove five copies of the defaults. | Chrome checked seven day labels in both modes and the 24 hour rows at 390, 760, 761 and 1280 px. |
| Frontend `bdff0ab4f`, `3ca823437`, `66dd0ef91` and `cb1ef19ab` | One presentation controls slots, gallery cover, editor and slideshow. Supply the entire image array and one capacity. Ignore uploads completed after changing owner or entity. | The original and current packages showed identical counter geometry for 0, 3 and 5 images at all four widths in the fixed-height form. Replacing the cover retained both other images. Editing, read-only opening and navigation passed with a local upload stub. |

The standalone width-only case collapsed on both versions. Checkpoint 23 tracks the sizing correction. Production JS and CSS totaled 14,911,086 bytes in backend and 3,359,155 in template, down 1,354 and 786 bytes.

### Compact images

Checkpoint 23 uses components `b1f80aa`, Base `77fecd4`, template `d2dad92` and backend frontend `33210212a`. Angular suites passed 254, 667, 7 and 1,345 specs. Both production builds, the 187 Node checks, 14 compiled checks, early signaling, public types and startup budgets passed.

Use `presentation="compact"` for logos and compact sets. A single slot sizes itself. Gallery covers share this rule. The image presentation type is in the existing core media entry so that the lazy editor can consume it without a circular import. The clients no longer need to coordinate `compact` and `autoSize`.

| Evidence | Chrome measurements with isolated host layouts |
| --- | --- |
| Components `7c6fd78` and template `c035767` | A standalone cover with only a width collapsed to 2 × 2 px on both earlier packages. At 390 px the corrected image was 359 × 205 px and the counter stayed inside the image. |
| Frontend `644556943`, `458f6a8d5` and `bd5a9bae6` | Respect the event editor's mobile 16∶9 ratio. The desktop event field, fixed-height form, operator logo and eight-slot help editor matched their previous dimensions. |

Across 390, 760, 761 and 1280 px, 232 samples of the four layouts stayed stable. The longest interval was 20.8 ms. Production JS and CSS totaled 14,909,368 bytes in backend and 3,357,346 in template, down 1,718 and 1,809 bytes. The initial bundles remained at 320.96 kB and 50.33 kB.

### Accordion actions and branding

Checkpoint 24 uses components `97407ba`, Base `d48d68e`, template `8434268` and backend frontend `243af940b`. Angular suites passed 258, 667, 7 and 1,345 specs. Both production builds, 187 Node checks, fourteen compiled checks, early signaling and both startup checks passed.

| History | Result |
| --- | --- |
| Frontend `ea658ab08`, `e2b06dd5e`, `794570847`, `67293eeda` and components `7c6fd78` | Tournament group actions use one SmartList outlet. Keep the guide IDs and the stage and group identity on the selected action. Badges use the item list and label size belongs to the accordion. The caller owns expansion. |
| Frontend `6035006f2`, `3a2f81245`, template `c035767` and components `608158d` | Logos and headers read the same live `UI_BRANDING` provider. The deployment service supplies the workspace name and logo. The accessible label can still describe a different action. |

In Chrome, 36 rows with group icons used one outlet at 390, 760, 761, 820, 900 and 1280 px. The desktop menu followed the trigger by 50 px on scroll. Enter opened the menu and Escape closed it without expanding the row. The original handler swallowed Escape. Both package entry points passed these cases. A separate row without a leading icon still placed the action in the middle on mobile.

Production JS and CSS totaled 14,907,348 bytes in backend and 3,355,933 in template. Initial bundles remained at 320.96 kB and 50.33 kB.

### Progress, local confirmations and copy feedback

Checkpoint 25 uses components `bacfefc`, Base `5d097bb`, template `f4361b1` and backend frontend `2b51e43ce`. Angular suites passed 260, 667, 7 and 1,345 specs. Both production builds, 187 Node checks, fourteen compiled checks, early signaling and both startup checks passed.

| History | Result |
| --- | --- |
| Frontend `54f232e55`, `2b12f1905` and components `7c6fd78` | The title fills the space between optional icons and the controls. Both variants passed the six-width accordion checks. |
| Frontend `27595314a`, `87da35280`, `644556943`, `458f6a8d5` and template `c035767` | The original animation uses a path length of 100. Passing 112 to the notification and two admin confirmations made the animation start 12% filled. All indicators now use the same path length. Giving a bar or load ring an explicit position selects controlled progress. |
| Components `3653a11`, frontend `0cc3f30c5` and template `2d555af` | The single global host uses the store. A local host supplies its dialog or null. Closing a local dialog cannot activate a pending store callback. The asset confirmation and guide launcher no longer set a second flag. |
| Frontend `cae16cb4e`, `ff18fb2ae` and template `c035767` | Keep the integration and affiliate labels. Reset copy feedback when the link changes or copying is disabled. Ignore a late failure for the previous value. |

Chrome measured progress at 0, 50 and 100% in confirmations. A resumed operation still showed 40, 70 and 100%. Across 390, 760, 761 and 1280 px all 106 frame samples kept one visible dialog and progress path. The longest interval was 39.6 ms. Busy Escape, cancel and confirm were checked separately. Production JS and CSS totaled 14,904,169 bytes in backend and 3,354,236 in template. Initial bundles measured 320.97 kB and 50.33 kB.

### Menu buttons, cards and guide visibility

Checkpoint 26 uses components `40e79c1`, Base `0456544`, template `fce0784` and backend frontend `5860fced4`. Angular suites passed 263, 667, 7 and 1,345 specs. Both production builds, 187 Node checks, fourteen compiled checks, early signaling and both startup checks passed.

| History | Result |
| --- | --- |
| Frontend `bfb6a32b9`, `458f6a8d5` and components `7c6fd78` | Both menu buttons now inherit their inputs, icon, labels, counters, palette and fallback behavior. The form value still controls local selection. The outlet owns list actions. The floating launcher retains its 350 ms long press. |
| Frontend `644556943`, `92cd7e65d` and `0af8d8655` | Three text-card inputs replace 19 settings. Pair and single ratings share one badge decision. The payment preview supplies no actions. |
| Frontend `e65e4086d`, `6035006f2`, template `fb6f968` and components `3653a11` | Setup replaced the install prompt in the apps. The standalone prompt remains available. A guide reports visibility after placement and handles Escape without requiring the caller to pass that flag back. |

The old guide ignored Escape in an isolated host after reporting that it was visible. The same test passed at 390, 760, 761 and 1280 px with 136 stable frame samples. A separate 691 samples of text and image menus found no missing panel, fade or layout change. Production JS and CSS totaled 14,897,528 bytes in backend and 3,348,184 in template.

At checkpoint 26 Chrome rendered 15 checkout rows. Twenty unchanged checks skipped price and menu work. A single selection still called the amount calculation 27 times, the capacity label 15 times and menu construction 13 times.

### Calls during Angular view checks

Checkpoint 27 uses Components `6d30ba5`, Base `1b7662e`, template `1a62e82` and backend frontend `05c0c8669`. All 264, 667, 7 and 1,345 specs passed respectively. Both production builds, 187 Node checks, the 14 compiled checks, early signaling, package integrity and startup checks passed. The two clients used the same local packages.

| Scope | Before sharing | Checkpoint 26 | Checkpoint 27 |
| --- | ---: | ---: | ---: |
| Components HTML and inline templates | 1,271 | 1,165 | 1,101 |
| Backend frontend | 2,320 | 1,943 | 1,899 |
| Template | 569 | 2 | 2 |
| Base Angular | 0 | 584 | 575 |
| Total call sites | 4,160 | 3,694 | 3,577 |

The Angular template parser covered all 130 external and 38 inline templates at this checkpoint. The counts include signal reads, built-in string operations and track expressions. They exclude events and host bindings. The original template and backend shared code, so removing one copy also lowers the total. These counts describe the source, not runtime work.

The eight configurations were checkout, the basket, the subevent timeline, the community board, recurring slots and three queries for landing, chat and showcase. The wider review also covered popup and form menus, badge and image preparation, profile support, operator inputs and the guide. The operator date formatter replaced existing calls to `formatDate`. Live input data and translations must stay current.

Headless Chrome rendered a list of 150 checkout cards using the two local AOT builds. Each run warmed up for 15 cycles and measured 45. Two runs per version and viewport used alternating order. A cycle selects a slot, adds and removes a shared option, then removes the slot. The results include synchronous Angular updates to the DOM. They exclude paint, native WebView and network time.

| Median duration in ms | 1280 px before | 1280 px after | 390 px before | 390 px after |
| --- | ---: | ---: | ---: | ---: |
| One selection | 1.425 | 0.245 | 1.447 | 0.250 |
| Shared option | 1.345 | 1.305 | 1.388 | 1.345 |
| Four operations | 5.680 | 3.162 | 5.695 | 3.312 |

Selecting one of 15 slots reduced price, capacity label and menu work from 27, 15 and 13 calls to one each. Shared capacity still affects other rows. The larger list retained the same prices, labels and selection states. Checkpoint 31 covers the older calls in Components.

### Form and list checks

Checkpoint 28 uses Components `3d06413`, Base `b197d8e`, template `0b1dc17` and backend frontend `4fffeed38`. All 271, 667, 7 and 1,345 specs passed respectively. Both production builds, 187 Node tests, 14 compiled browser checks, early signaling, startup boundaries and the 760 px audit passed. The two apps used the same locally packed snapshot. Initial bundle sizes held at 320.97 and 50.33 kB. Combined JS and CSS fell by 4,897 and 5,304 bytes respectively.

| Change | Evidence |
| --- | --- |
| Cards and accordion | Image, info, text and single-row display values are prepared on input changes. The accordion reads selection and expansion from the item. |
| FormFlow | Twenty forced checks on a 20-field form read no unchanged text values. A keystroke read one. Nested bindings update matching controls across pages while keeping sibling references. Save tracks edits, external writes, disabled and saving states. |
| Schedule and route | The slot value accessor in Components `608158d` could overwrite explicit read-only access. The route renderer also forwarded the same disabled flag three times. The control now receives it from the directive through its value accessor. Read-only map access remains available. |
| SmartList | The list prepares row contexts, actions and anchors together. A 150-row spec checks reference reuse, live selection mode, image visibility, replacement data and cursor changes. |
| Indicator | Frontend `54f232e55` measured the host with ResizeObserver. `96ea22af1` hid the ring until its first valid size. `f08324273` moved the component into the package. The 34 direct backend uses, 11 Base uses and 18 library uses share this implementation. |

The template parser counted 705 calls in Components, down from 1,101 at checkpoint 27. This includes signal reads and excludes events. The other three sources were unchanged. Use these counts to locate repeated work. Timings below measure specific interactions.

Headless Chrome ran isolated local AOT builds at checkpoints 26 and 28 with 150 checkout cards. Scroll tests used two runs per version and width in alternating order. Each run covered 3,000 px down and back, produced 240 scroll events and reached every sampled position. The script time is the mean total for one run. Frame intervals come from requestAnimationFrame. The form used 12 inputs, four text areas and four menus. All 280 input events per run reached the model and focus stayed in the edited field.

| Measurement | 1280 px before | 1280 px after | 390 px before | 390 px after |
| --- | ---: | ---: | ---: | ---: |
| Scroll script time in ms | 976.5 | 392.5 | 1,672 | 663 |
| Median frame interval in ms | 33.33 | 33.33 | 16.67 | 16.67 |
| Intervals above 25 ms out of 480 | 308 | 280 | 0 | 0 |
| Two form edits, median ms | 1.788 | 1.527 | 1.820 | 1.497 |
| Two form edits, p95 ms | 3.110 | 2.345 | 2.645 | 2.140 |

A follow-up rotated checkpoints 26, 27 and 28 with 15 warm-up cycles and 100 measured cycles per run. Each entry below gives the median and p95 in ms across 300 samples. All selected states, prices and final rows matched. The last optional place belongs to the checkout slot picker. A separate trace at both widths showed that choosing Extra changed the visible price of one card from €20 to €25. Of 150 cards, 148 had menus. The selected menu and 147 other menus changed, with the latter showing the option as unavailable. The p95 for this step rose even as the full cycle improved.

These measurements cover local Angular event handling and change detection on fixed data. They exclude the server, input latency and paint. The 150-card test raised the page size and removed the mobile cap. With the normal 15 cards, the same step took 0.225 / 0.315 ms at checkpoint 26 and 0.240 / 0.770 ms at checkpoint 28 on desktop. At 390 px the results were 0.235 / 0.370 and 0.235 / 0.630 ms. Each pair is the median and p95 of 300 samples.

| Operation | 1280 px at 26 | 1280 px at 27 | 1280 px at 28 | 390 px at 26 | 390 px at 27 | 390 px at 28 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Select one | 1.300 / 1.790 | 0.230 / 0.400 | 0.225 / 0.385 | 1.375 / 1.870 | 0.230 / 0.485 | 0.220 / 0.350 |
| Take last optional place | 1.275 / 1.770 | 1.265 / 2.065 | 1.225 / 2.240 | 1.360 / 1.935 | 1.310 / 3.165 | 1.210 / 2.225 |
| Select, add option, undo, remove | 5.223 / 6.655 | 3.100 / 4.370 | 2.972 / 4.555 | 5.565 / 7.280 | 3.192 / 8.140 | 2.890 / 4.700 |

An isolated production-mode Angular test rendered 60 indicators using the earlier implementation, an experimental computed geometry signal and the current fields. Across both widths and both test orders, median state changes took 0.818, 0.676 and 0.688 ms. The two optimized versions changed places across runs. Median script time per resize was 1.134, 0.980 and 0.771 ms. All three hid the placeholder dimensions, matched SVG output and followed a subsequent fractional resize after two frames. These are Chrome viewport measurements. Native WebView performance remains unmeasured.

### Checkpoint 31 · Components review complete

| Area | Result |
| --- | --- |
| Components `3536f4a` | 295 specs in 54 files. No Sass interpolation warnings. Calendar and info card CSS matched byte for byte before and after quoting the badge names. |
| Base `5da01eb` | 667 Angular specs. All nine public menu type checks passed against the packed library. |
| Template `41d515c` | 7 Angular specs and 83 Node tests. Production JS and CSS totaled 3,337,694 bytes, down 44,177 from checkpoint 15. Initial load was 50.33 kB. |
| Backend frontend `b731778d1` | 1,345 Angular specs and 104 Node tests. Production JS and CSS totaled 14,884,978 bytes, down 132,833 from checkpoint 15. Initial load was 320.97 kB. |
| Both apps | Both builds kept lazy entry and authentication boundaries. Lockfiles agree on the two local tarballs. No packages were published. The 760 px viewport audit passed. |
| Compiled backend UI | Fourteen application scripts, the list group and snap check, and early signaling passed. The open case menu moves its badge between buckets and hides zero counts. |

The full run passed 2,314 Angular specs and 187 Node tests. The server-driven signaling E2E and physical Android checks are outside this run.

| Change | Verification |
| --- | --- |
| List and fullscreen | `35c8b7b` and `3536f4a` cover replacement, addition, duplicate rejection, deletion, reinsertion and refill. Removing two loaded rows from a total of 14 leaves 12. Explicit deltas still take precedence. Both arrows use the same step and column count. |
| Menus and popups | `f457a9c` and `3257aa3` share option state, filtered tabs and counter timers. A 150-option test checks the selection limit once per render and enables the final option after deselection. The popup header and toolbar share one action template. |
| Forms and cards | `45a602a` covers unchanged summaries, validation across fields and live review text. `2589de4` reuses map actions for equivalent stops. The unused `mapLabel` option was removed. Use `mapAriaLabel` for the accessible name. |
| Chrome | Isolated card menus passed five cases at 390 and 1280 px. At 390, 760, 761 and 1280 px the guide displayed new sections, restored fallback text and closed on Escape. Twenty unchanged checks per width caused zero further section lookups. The 136 sampled frames stayed visible and in bounds with a maximum gap of 17.5 ms. |

The Components parser count fell from 705 at checkpoint 28 to 92 across 39 templates. This includes 66 signal reads and 26 method calls for live state, including conditional menu rows, labels, form formatters and validation. Ordinary callbacks can change without replacing the input model. Event and host bindings are excluded. The other frontend counts stayed at 575 in Base, 2 in the template and 1,899 in the backend frontend.

These are source counts. The earlier Chrome timings apply to the measured revisions and layouts. Desktop Chrome with a narrow viewport cannot establish Android WebView performance. See [139.05](#msc-13905--browser-and-android-verification) for the device comparison.

## Frontend assets and mobile packaging

**139.02 completed.** Base `9216970`, template `d315411` and backend frontend `ec4a6f0a5` were tested locally. Both clients used the same cached, unpublished Angular package. The build profiles remain production HTTP and standalone GitHub Pages as described in the [backend 1.5.0 notes](releases/v1.5.0.md) and [template release notes](../../../myscoutee-template/guides/development/reference/release-1.5.0.md).

| Files | Template before | Template now | Backend before | Backend now |
| --- | ---: | ---: | ---: | ---: |
| App-owned `src/assets` | 35 | 6 | 157 | 149 |
| Production `assets` including call WASM | 36 | 18 | 149 | 148 |
| Standalone `assets` including call WASM | 36 | 18 | 158 | 157 |
| Production `assets` plus `media` in bytes | 10,091,903 | 9,319,106 | 15,943,538 | 15,942,933 |

### Media ownership and verification

| Group | History, decision and check |
| --- | --- |
| Profiles | The former template frontend bundled 18 WebPs in `c035767`. All 772,702 bytes match the public MinIO fixtures in template `83acc88`. HTTP keeps the existing public keys. Local and Pages use the same six photos at that pinned GitHub revision. All 18 remote files were fetched and compared with both local copies. The backend keeps its own demo identities and remote portraits. |
| Stored photos | Local bootstrap updates old bundled paths in saved profiles, chat members, senders and read receipts. New messages take the profile image from the user record. Specs check sizes, repeated loads, custom URLs, deleted photos and edited messages. Both Mongo seed sets still match the profile keys. |
| Demo selector | Both previous selectors hid a failed image without showing initials. The shared selector now overlays the image on the initials. In isolated Chrome at 390 and 1280 px, 50 ms samples covered both successful and blocked small-image requests. IndexedDB contained four profiles and four message copies with matching sender and reader photos. |
| Branding | Base ships six identical icons and two heart images with the branding permissions. Both manifests keep their install paths, the template root favicon uses the same ICO, and the backend retains its three card images and 1024 px iOS icon. Upload fixtures, manuals and publication tools read artwork from the installed package after frontend dependency installation. |
| Fonts and calls | Backend `0cc3f30c5` and retired template `2d555af` shared the Components fonts. Both clients still emit the same 56 font files and the same on-demand Wire WASM. Only the template copies the title TTF, license and attribution from Base. Chrome confirmed the title font loaded. |
| Translations | Each app retains its versioned catalogs. The two template languages each have 1,818 messages and the four backend languages each have 9,189. Their keys match within each product. The output files match the previous builds byte for byte. Base specs cover cache replacement and offline language selection. |
| Examples and product files | All four Sample Card SVGs match the local, demo and E2E seed references. The backend retains the five runtime files for the affinity graph, 122 English and Hungarian illustrations matching the help sections, two payment SVGs, fitness artwork and article fallback. The graph README stays in source. |
| Articles | Backend `d9e2a1c84` kept eight WebPs and provenance data in local and Pages builds. The [1.4.5 release](releases/v1.4.5.md) moved server media to WebP. HTTP uses public media keys. During HTTP failover to local data the missing illustrations now use the precached article SVG. Tests cover all eight images in cards and details, healthy HTTP, Pages paths, saved service references and external URLs. |
| Offline shell | Backend `2f1ac97f6` cleared cached debug state. The template now clears both readiness and debug on offline navigation. The worker tests, stamped HTML, separate cache prefixes, app versions, Pages redirects and manifest icons were checked. Only HTTP builds include the nginx recorder script. |

The Base suite passed 669 specs. After the Node ESM import correction, 47 focused Base specs passed again. The template passed 7 Angular and 84 Node tests. The backend passed 199 targeted Angular and 104 Node tests, then 21 Angular checks in the final focused run. Both Pages builds opened in isolated Chrome at both widths. These checks used local fixtures and did not exercise a live server or native WebView.

### Mobile packaging (139.03)

**Build each frontend outside its parent checkout.** Copy just the template’s `frontend/` tree or check out the backend’s frontend repository by itself. In each clean directory, install the declared dependencies and use the app’s own configuration and supplied build credentials. Build the web client and its Android package without the parent project or server. Verify that each APK contains its own web output.

**Mobile packaging is part of each frontend build.** The backend keeps its existing frontend repository as a submodule at `frontend/`. The template keeps `frontend/` in its own repository. The shared Android, iOS and Huawei projects belong in `myscoutee-base/mobile/`. Each frontend supplies its web output and app-specific settings through the same build inputs for a source checkout or a versioned dependency. Keep the existing native bridge and update contracts.

| Current mobile checkout | Destination after migration |
| --- | --- |
| Native projects, WebView bridge, signing logic, update handling and reusable tests | `myscoutee-base/mobile/` |
| Identity, icons, app-specific strings, server origins and native extensions | Each app’s `frontend/mobile/<platform>/` |
| Android signing and Firebase files | Move `keystore.properties`, `app/release.keystore` and `app/google-services.json` together under the backend's `frontend/mobile/android/`. Preserve these paths and their Git ignore rules. The template supplies its own files. |
| Other required ignored files, including SDK configuration in `local.properties` | Move each with the project it configures, with the same relative path and ignore rule. |
| `android/myscoutee-frontend`, generated `assets/www/`, Gradle caches and build outputs | Retire the nested checkout and regenerate outputs from each frontend. Delete the old local mobile checkout after verification. |

Apply the destination ignore rules before moving private inputs. Check that the files remain untracked and excluded from package archives. Remove the old repository dependency from builds, CI and workspace configuration. Do not retain a symlink, fallback checkout or extra configuration directory for the migration.

Android release signing in `android/app/build.gradle.kts` (commit `f671a2d`) uses the ignored `android/keystore.properties`. Its local `storeFile` resolves to `android/app/release.keystore`. Verify a signed APK from the new location against the previous release certificate before deleting the original copy. Repeat the isolated builds after removing the local checkout.

The parent (`77611bf8d`) and nested frontend (`344d79a92`) had clean tracked files and no stashes on 2026-12-21. Both matched their live `origin/master` branches. Repeat the check before removal.

Mobile inspection at `myscoutee-mobile` revision `77611bf` found one frontend input. Android Gradle and `android/scripts/build-frontend.sh` both point at the backend frontend submodule. Huawei uses that Android build. The iOS workflow, `ios/prepare.sh` and `ios/Scripts/bundle.cjs` use the same path. The iOS script reads the heart logo and the backend's 1024px icon, which the template lacks. The existing CI mobile build numbers advertise releases to the API. They do not build a template APK.

### MSC-139.03 · Standalone Angular and mobile builds

| Owner | Checked revision or input | Result |
| --- | --- | --- |
| Base mobile | Native sources from `77611bf`, moved in `1383dec` | Shared Android build, WebView bridge, signing, update logic and dormant iOS and Huawei sources. No nested frontend or private app files in the npm package. |
| Backend frontend | `d3416e101`, `ea2cd4128` | Angular plus native inputs. The APK retains application ID `com.myscoutee.mobile`, release certificate from 1.5.2 and next version code 8. |
| Embedded template | `6e42eb6`, `6015783` | Independent `com.myscoutee.template` debug APK, code 1. A derived app must set real origins, signing and optional provider credentials. |
| Isolated checkout | Before and after removing the old local mobile repository | Two clean builds per app. Both APKs matched all web files by path and bytes, 303 backend and 112 template. Android JVM tests passed. No parent checkout, backend service or sibling source was present. |
| Product tools | Paths for dev, prod, E2E, Pages, QA, packaging and documentation | 104 backend and 84 template Node checks passed. Both i18n audits, 12 packaging checks and 7 nginx route tests passed. |

The old mobile repository and nested checkout had no local-only branches, tags,
stashes or edits. The backend's four ignored Android inputs were compared byte
for byte before removal. The iOS workspace passed 4 bridge and 6 configuration
checks. Native iOS and Huawei builds remain disabled.

The nginx inventory predates the shared controllers. The MSC-133 packaging
inventory covered only four domains. Rebuilding the domain list from Base,
including inherited AuthEndpoints and DeploymentEndpoints mappings, and reading
the shared document routes restores both original public route maps byte for byte.
The template reads its routes from the installed Angular package. The backend
extends the same package with its own routes.

### MSC-139.04 · Matrix verification

| Owner | Inputs | Verification |
| --- | --- | --- |
| Base | `43bcf40` and `c0840e4`, version 1.6.0 | All nine outputs. 669 Angular specs passed. A Maven Central 429 cleared on Java retry in [Actions](https://github.com/fssrepository/myscoutee-base/actions/runs/50921761594). Compared the [updated build](https://github.com/fssrepository/myscoutee-base/actions/runs/50926680323) to GitLab 666. |
| Template | `0e6d4fe` | [Actions](https://github.com/fssrepository/myscoutee-template/actions/runs/50927625445) and GitLab 662 produced identical manifests, web archives and unsigned release APKs. GitLab 667 used the same web bytes with `ANDROID_SIGN=true`. The downloaded APK matched the disposable signing certificate. Removed the test inputs. |
| Backend frontend | `d0a97a624` | [Actions](https://github.com/fssrepository/myscoutee-frontend/actions/runs/50927620550) and GitLab 663 built unsigned APKs. Compared GitLab 663 and 669 with Android SDK tools. Only 669 contained the synthetic Firebase configuration. Both APKs were unsigned and the web archives matched. |
| CI | `770ea46` and workflow `11236a5` | 31 adapter tests and seven frontend tests passed, including registry transfer against an in-memory endpoint, digest checks, invalid flags, cleanup and disabled Android. GitHub tagged publication, private signing and live Firebase delivery remain untested. |
| GitLab qualification | Local group runner, API pipeline, `LAB_MATRIX_CHECK=true` | Each manual job published a unique QA tag, generic package and release links. Downloaded every linked file, checked SHA-256, removed the temporary release, tag and package. No downstream or deployment jobs. |
| GitHub qualification | Feature branch builds, temporary draft with no tag | The Base draft round trip verified 9 packages and the manifest. The tagged publishing job stayed gated. No public release or package-registry write. |
| Server | Packaging `a7ec07a` | 12 packaging checks, 18 Compose selections across the two products and 3 build profiles. An explicit language wins, an unset variable reads server/.env, and an empty or missing value selects Go. |
| Retired GitLab frontend | Project 13, upstream master includes `5161760` and all 3 tags | Removed after preserving the Pages deployment references. GitLab reported 11,539,928 bytes. Removing six retained build archives freed 35,475,456 bytes. No local template-server project remained. |

GitLab 666 and the updated GitHub run used the same Base revision. The comparison found
identical file contents for all npm modules, source archives and the NuGet
package. The Java archive recorded `FROM-CACHE` versus `executed` in the
compilation report. Every Java artifact matched. The private runner's restrictive
checkout modes changed the npm tarball hashes. The qualification job now applies
Git's file modes to tracked sources inside the isolated clone before packing.
Private inputs stay outside the package.

The application tag triggers the frontend workflow. The backend checks out
only its pinned frontend and targets the frontend repository. The template
publishes in its own repository. The build jobs have read access and release
publication requires a matching tag and locked stable dependencies. The backend
needs release access to the pinned frontend repository. Manual runs are build-only.
iOS and Huawei are disabled.

The same Gradle task assembles the production APK for both modes. The GitHub
repository variable or GitLab CI/CD variable `ANDROID_SIGN` defaults to `false`.
This produces `frontend-<version>-android-unsigned.apk`. Version tags also publish
the unsigned intermediate through the calling repository's GitHub Maven registry.
An installable update requires the original app signing key. An explicit `true`
requires the signing files. Missing inputs fail that build. GitHub branch checks
remain unsigned. GitLab qualification used a disposable key and synthetic data.

The Android Firebase client configuration is independent of signing. Only the
backend uses it here. The Android app reads the generated resources in
`MainActivity.getNativeFirebaseAuth` and the messaging bridge checks
`BuildConfig.FIREBASE_CONFIGURED`. The web client obtains its own settings from
`/deployment/configuration/firebase-config`. Both v1.5.0 DEBs matched their
published SHA-256 values. The package and nested image inspection found no live
Firebase credential. The server mounts its own service account at deployment.

### MSC-142.05 · Rendering review

Starting revisions are Base Angular `c0840e4`, template `f498923` and backend
frontend `bc1508e09`. The table counts ordinary component method calls in
Angular bindings and inline templates. Event handlers, detected signals and
unclassified service calls are outside the count. One binding can include
several calls. The counts measure work remaining for inspection, not speed.

| Area | Initial templates | Initial calls | Removed | Still present | Templates still containing calls |
| --- | ---: | ---: | ---: | ---: | ---: |
| Base Angular | 12 | 128 | 128 | 0 | 0 |
| Template | 1 | 1 | 1 | 0 | 0 |
| Backend, 20+ calls | 17 | 676 | 676 | 0 | 0 |
| Backend, 5–19 calls | 34 | 294 | 294 | 0 | 0 |
| Backend, 1–4 calls | 28 | 59 | 59 | 0 | 0 |
| Total | 92 | 1,158 | 1,158 | 0 | 0 |

Changed source and spec files since the checkpoint: Base 27,
template 5, backend frontend 195.

#### Rendering checks

- Reviewed earlier entries in the template frontend (`fb6f968`, `2d555af`),
  backend frontend (`6035006f2`, `61f4b71f8`) and Base (`8ed5291`, `d48d68e`).
  Sample cards retain calendar properties and cursor pagination. The demo
  selector resolves role-specific visibility when replacing its users. The
  password meter keeps the original ASCII score and Unicode validation rules.
  Document accordion rows follow language, contact, selection and open state.
  The targeted run passed 14 Base tests and one isolated template service test.
- The template chat in retired frontend commit `c035767` and the workspace
  chat in `592d15506` counted reactions in order of first appearance. Both
  use the same pure pipe on replaced reaction arrays. The Base package built
  and passed 18 focused specs including a live reaction replacement.
- Workspace filters introduced in `87da35280` now render four sections with
  one typed menu loop. Selecting or removing an option rebuilds its model
  and preserves the other menus. The event editor tracks publication status
  along with the store's read-only signal. The checkout callback still reads
  the selected payment method. The packed Base was installed in both clients.
  The backend frontend passed 43 focused checks in eight files.
- Asset checkout and event baskets now retain unchanged rows. The 15 focused
  tests included adding, replacing and removing items and changing currencies.
  The two timeline views from `eceaa3a27` and `458f6a8d5` share the chart
  calculation and retain their own vertical scales. The operator and chart
  run passed 26 tests. Another 20 checks covered scheduling and live job
  progress, including the transition from 99 percent to completion.
- The pricing editor from `a8ccfc27e` and `9708ae64d` still had four choices
  after `3a2f81245` added realtime payment currencies to the workspace.
  It now uses the same deployment service as cash receipts. Online choices
  come from the server snapshot and local choices from the demo exchange
  rates. Saved codes survive delayed or missing rates. Checkout, assets,
  slots and pricing display the currency code without symbol overrides.
  The targeted run passed 23 tests in five files including HUF retention.
  Neither Base nor the template owns a payment editor.
- Checkout selection and optional capacity from `69c83204b` and `644556943`
  now update the same prepared slot summary. The policy panel and its
  editor share the consent state and keep row identity when approval arrives.
  The run covering these changes passed 63 tests in 11 files. Chrome on
  390 and 1280 px kept 150 rows over 240 scroll steps and returned to zero.
  Both views showed HUF 20, 25 and 20 after adding and removing an extra.
  Two samples 65 ms apart at each step showed no intermediate wrong total.
- Chat menus and thread state from `42a2af353` and `02a81c159` update on
  message, membership and selection changes. The chat run passed 64 tests.
  A second run passed 16 tests, including shared local audio reads and
  image markup from `394dec7b9` in the help editor and seeded documents.
- The tournament, contacts and profile run passed 22 checks. Two matching
  review controls introduced in `644556943` now share one status menu.
  Four checks covered queue counts, paging and report links. The landing
  list queries from `69b8f9e38` now use the same prepared cards as the page.
  A combined run passed 110 checks in 20 files, including network changes,
  articles, checkout, tickets, payment methods and content moderation.
- The subevent and group editors passed 46 focused checks. Another 16 covered
  the event editor, including draft updates and slot overrides. The report,
  leaderboard and feedback run passed 127 checks. The profile, coupon and
  feedback forms passed 15 checks, including reopening an untouched profile.
  Experience imports, help and landing links passed 57 checks.
- The home deck now prepares slides per row. Both suggestion lists share one
  pass over the social cards. The asset editor tracks the form type and
  category separately from free text. The local Angular build and 58 focused
  tests passed. Replacing one item while reordering two rows rebuilt only
  that item. The same test covered selection, locale, grouping and deletion.
- The shared event rows and membership views passed 202 focused tests.
  Another 115 covered subevent positions, summary counts and live updates.
  The activities popup now reads filters and paging from its store. Changing
  an event invalidates the corresponding card. The onboarding test reads
  both input signals and verifies a subsequent message change in place.
- The full run passed 673 Base tests, seven template tests and 1,362 of
  1,363 backend frontend tests. The only failure compared a signal directly
  with text. After correcting that expectation, all 16 tests in the three
  selected specs passed. The two clients also passed 55 and 72 Node checks
  for startup, caching, recovery and push.

### MSC-139.05 · Browser and Android verification

On 22 December 2026, Chrome opened the production builds at 1,280 × 900
and 390 × 844 against separate disposable Go E2E stacks. Both clients
opened demo entry, accepted consent, signed into the same seeded account
as their baseline, opened the chat list and a conversation, and displayed
the notification list and permission controls. Both local deployments
reported push unavailable. The final passes had no uncaught page errors
or same-origin HTTP failures.

The initial production comparison exposed a load-order regression. In
Base `32d0c51`, the worker manifest mapped packaged modules to the same
source keys as the application. The chosen adapter could depend on Angular
output order. The backend then fetched 434,787 decoded bytes of workspace
code on entry. The network initiator was the shared landing chunk's
dynamic import of `HTTP_ENTRY_ADAPTER_TYPES`.

Base `e49e9e1` preserves application entry keys and only assigns unclaimed
keys to Base. A regression test failed before the fix and passed for both
output orders. Base `596bb2a` and frontend `f096a4177` also exposed a
dependency from shared account actions to the default adapter registry.
Operator settings imported the default concrete services in the same file.
Base `2339080` and frontend `7cfa013db` split both shared owners from their
concrete implementations. Each production manifest now contains one entry,
one workspace and one local adapter group. The template uses the default
bindings and the backend uses its own. The focused run passed 56 Base
tests, 118 backend tests, 14 template and 19 backend startup checks.

The 1.6.0 archives from GitLab runs 662 and 663 used the same Angular
source trees as the starting commits above. The final local builds used
the sources and lockfiles committed in template `6ef2d1c` and frontend
`7cfa013db`. Sizes below are uncompressed bytes. Entry includes main and
its preloaded chunk. Nginx serves the optional diagnostic script separately.

| Client | Root JS files | All root JS before → after | Entry JS before → after |
| --- | ---: | ---: | ---: |
| Template | 29 → 29 | 3,290,256 → 3,290,663 | 1,406,546 → 1,406,988 |
| Backend | 91 → 86 | 14,838,594 → 14,818,399 | 1,790,096 → 1,788,509 |

#### JavaScript on first use

Chrome DevTools measured additional script requests per step on desktop.
The first reload disabled caching. A priming pass and normal reload
followed, with service workers blocked to isolate the HTTP cache. All
warm script names and decoded sizes matched the cold run. Warm script
transfer was zero through the conversation on both revisions.

| Client and action | Scripts | Cold transfer B before → after | Decoded B before → after | Warm hits |
| --- | ---: | ---: | ---: | ---: |
| Backend entry | 3 | 474,752 → 474,266 | 1,820,761 → 1,819,176 | 3 |
| Sign-in | 6 | 549,102 → 549,319 | 2,330,886 → 2,321,732 | 6 |
| Chat list | 3 | 127,638 → 128,221 | 568,222 → 568,431 | 3 |
| Conversation | 0 | 0 | 0 | 0 |
| Template entry | 4 | 374,979 → 375,386 | 1,438,811 → 1,439,252 | 4 |
| Sign-in | 6 | 223,650 → 224,011 | 949,492 → 948,681 | 6 |
| Chat list and conversation | 0 | 0 | 0 | 0 |

<details>
<summary>Production script names by first request</summary>

| Client and step | Before | After |
| --- | --- | --- |
| Backend entry | `chunk-0fbe5f40.js`, `main-bb09999f.js`, `chunk-689dc68f.js` | `chunk-de006d44.js`, `main-e23cdc6f.js`, `chunk-5cae7135.js` |
| Backend sign-in | `chunk-f0173245.js`, `chunk-9bc4a1d4.js`, `chunk-701dc291.js`, `chunk-2080bcdf.js`, `chunk-59449912.js`, `chunk-7a9fe67b.js` | `chunk-1a19579a.js`, `chunk-1613876f.js`, `chunk-c823a1ae.js`, `chunk-b731178f.js`, `chunk-0373b1d0.js`, `chunk-e03a5a04.js` |
| Backend chat list | `chunk-05a4f8b7.js`, `chunk-237d69c1.js`, `chunk-2e0c54f5.js` | `chunk-63edfcdd.js`, `chunk-237d69c1.js`, `chunk-7d1a448e.js` |
| Template entry | `chunk-b6868117.js`, `main-146f2c81.js`, `chunk-6100a662.js`, `chunk-9616f146.js` | `chunk-a6dc1e84.js`, `main-ef8ef005.js`, `chunk-c661307f.js`, `chunk-33812604.js` |
| Template sign-in | `chunk-15f6896e.js`, `chunk-cd1c33f5.js`, `chunk-96efaa8d.js`, `chunk-e7b308f3.js`, `chunk-5b25cf1f.js`, `chunk-6721d841.js` | `chunk-76c59ecf.js`, `chunk-b8eceeb5.js`, `chunk-a94b7664.js`, `chunk-21f7d071.js`, `chunk-305332e9.js`, `chunk-94b947b0.js` |

</details>

A separate localhost test loaded the stamped production service workers
in headless Chrome. On both clients and viewport widths, the waiting
worker reported the new build ID. After activation the controller
reported that ID and the prior application cache remained available.

#### Android

Device 22126RN91Y running Android 14 and WebView 159.0.8154.107
opened the local Template debug APK against the Go server. The device
showed the location and notification prompts and both permissions were
granted. The notification prompt used the native bridge directly. This
build had no Template Firebase client, so the app correctly kept the
push control unavailable. Demo login used the local authentication API.

A local API response supplied the test header `X-MyScoutee-Mobile-Build`
with `apk/2`. Android posted one update notification for the direct
install. Installing debug build 2 over build 1 retained the demo session
and dismissed the notice.

The same phone then ran the backend frontend (`cdc5e9c01`) as
`com.myscoutee.mobile.debug` alongside the existing MyScoutee 1.5.2.
The test used the existing Gradle input `-Pmobile.app` with a separate
copy of the mobile app properties and Android profiles. Only the display
name and application ID differed. Both local debug APKs matched all 298
files in the backend Angular production build.

The local Go server accepted demo sign-in. The phone opened the chat
list, a conversation and the notification list. The chat WebSocket
connected. Android granted location through the app and notification
permission through the native bridge. The debug ID has no configured
Firebase client, so the in-app push switch stayed disabled.

With build 8 installed, the local test server advertised `apk/9` in
the update header. Android posted one update notification. Installing
build 9 over build 8 retained the session, reopened `/game` and cleared
the notice. Both disposable apps were removed after testing. The original
backend app's version code, version name and last update time were unchanged.

The scroll fixture first omitted fonts. An independent check against
the real app then found that Android also sent every `/media/` request
to the server. With the local connection removed and the cache disabled,
the bundled icon font failed while the packaged favicon worked. Base
`21305f9` lets the WebView and worker read packaged top-level fonts.
The server retains public media, nested uploads and explicit routes.
The same offline check then loaded and decoded all 128,352 bytes of
Material Icons with and without the service worker. Both Android clients
passed four local tests each. All 56 packaged font files in each APK
matched their Angular outputs.

On the backend phone builds, both before and after the update, the
same disconnected test decoded Material Icons (128,352 bytes) and
Roboto (21,884 bytes) with the worker active and bypassed. With the
connection available, the server handled a public media request and
returned HTTP 200.

The [release checklist](TODO.md#msc-141--160-release) covers store updates
and the device owner’s manual Firebase checks after deployment. No production release ran.

The final feature branch passed the [Base matrix](https://github.com/fssrepository/myscoutee-base/actions/runs/50954775845)
and both web and Android builds for [Template](https://github.com/fssrepository/myscoutee-template/actions/runs/50954794963)
and the [backend frontend](https://github.com/fssrepository/myscoutee-frontend/actions/runs/50954805497).
The publication jobs were skipped. The phone test used a debug APK.
The CI packages stayed unsigned.

#### List and form performance

Headless Chrome and the phone rendered the same two local Angular
component builds with fixed data. These fixtures isolate rendering from
API traffic. They predate the final packaging fixes. An initial run
omitted font responses, so the numbers below use the repeated run with
the actual Material Icons and Roboto files available. Each build ran
twice per device, with the order reversed on the second pass.

Each trial scrolled 150 checkout slots down 3,000 CSS pixels and back
over 240 frames. Each 20-field FormFlow trial dispatched two input
events per cycle, one text input and one textarea, each followed by an
Angular tick. It discarded 40 warm-up cycles and recorded 100. Form
times exclude paint, physical typing and network latency.

| View | Mean script time per scroll, ms | Frame median / p95, ms | Form cycle median / p95, ms |
| --- | ---: | ---: | ---: |
| Chrome 1,280 | 471.5 → 288 | 33.3 / 50.0 → 33.3 / 33.3 | 1.695 / 2.519 → 1.600 / 2.444 |
| Chrome 390 | 728.5 → 553.5 | 16.7 / 16.7 → 16.7 / 16.7 | 1.332 / 2.070 → 1.627 / 2.469 |
| Android WebView 360 | 1,827 → 1,618 | 16.7 / 16.8 → 16.7 / 16.8 | 4.600 / 6.495 → 4.700 / 7.500 |

All requested scroll positions were reached. Each run returned to the
top with the original row count. The input values and focus survived
the edit sequence. The phone used 11.4% less JavaScript time while
scrolling. Median frame time was unchanged. The two mobile layouts
showed slower form samples. These measurements do not establish an
application-wide speedup.

### MSC-139.06 · Dating Lite on Go

The backend and template choose one server at build time. An explicit
`SERVER_LANGUAGE` selects it. Otherwise the project default applies,
with Go as the fallback. The build matrix covers Base packages and
frontend targets. The following checks cover the [Dating Lite behavior](releases/v1.5.1.md#dating-view).

| Java reference | Go coverage and result |
| --- | --- |
| `EventSchedulerTest` | Eligible public members with affinity links formed one room. The job counted two people. A pending member, a non-public member, an undersized roster, a deleted event, a work event and an event outside the configured scope produced no extra assignments. |
| `EventSchedulerTest` and `BackendChatServiceTest` | The second scheduler check skipped a run that was no longer due. Repeating the assignment kept one room, one welcome, two owner copies, one outbox item and one in-app notice per member. Nonmembers could not read the chat. |
| `BackendChatServiceTest` | Both owners received one unread message. Opening the first page twice cleared only the reader’s count. A reply, a retry, an unauthorized edit and a valid edit preserved the correct counters and previews. |
| `UserLoginSessionServiceTest` and `BackendHomeUserProfileServiceTest` | Demo sign-in, session reuse, invalid and conflicting attempts, logout, Lite by default, stored mode changes, owner checks, all four visibility choices and separate Chat, Contacts and Advanced counts passed. |
| `HomeGameCardsServiceTest` | Saved filters, profile details, inclusive bounds, visibility, workspace and operator exclusions, counts before pagination and the next unseen card passed. |
| `NavigatorContactsServiceTest` | Cross-workspace and unsaved contacts were refused. Repeating a request or approval preserved one notification and the correct pending count. Only the recipient could approve the current version. Chat opened after approval. |

The first scheduled test reproduced a missing unread count. The Go
implementation introduced in Base `71c9dd4` used an empty sender for both
edits and system posts. Java's `initialSystemMessageIsStoredOnceAndIncrementsEveryParticipantChatCounterOnce`
and both Java chat implementations count a new system message for every
owner. Base now updates previews separately on edit and batches the user
counter writes on insertion. The existing message ID prevents duplicate
increments on replay.

Go 1.26.2 ran `go test -count=1 -v ./...` in the Base, backend and
template Go modules. The application workspaces resolved the Base module
to the tested checkout. Base passed 23 tests and the backend passed 19.
The template compiled with no Go test files. A separate local check with
the template's default chat presentation verified the support chat
counter after insertion, replay and read.

Four additional tests passed in the backend Go module with
`go test -count=1 -v -tags=integration ./domain/accounts/controller ./domain/events/controller`.
Set `MYSCOUTEE_TEST_MONGO_PORT` and `MYSCOUTEE_TEST_REDIS_PORT` to the
loopback ports of disposable instances. The run used MongoDB 8.2.5
as a single-member replica set and Redis 8.6.1. Each test dropped its
own generated database. The test job used a due daily interval and
synthetic event data. It verified in-app delivery locally. It did not
exercise a live Netcup schedule, an external push provider or a VM.

## MSC-139.07 · React example and frontend selection

Both frontend roots select one web build with `FRONTEND_FRAMEWORK`.
Unset and empty values select Angular. The backend ships Angular only.
Selecting React there stops before npm installation. The template can run
`FRONTEND_FRAMEWORK=react make -C frontend web` and use the same selection
for Compose or a native build. Angular remains the release default.

The Base package `@fssrepository/myscoutee-base@1.6.0-react` contains a
small React 19 and Vite hike invitation. It reuses the Base launcher
artwork. It needs no Components package, account or server-side state.
The template supplies the title and version. The monolith keeps its
checked-in route policy for this single page. It has no client router.
The [full React client proposal](reference/archived-proposals.md#msc-143--reusable-components-and-react-template) was cancelled.

The native extraction in Base `1383dec`, frontend `ea2cd41` and template
`6015783` used the same Angular output directory. Android and Huawei now
package the selected production files. The iOS bundler reads the module
and stylesheet from the selected page and still checks Angular's startup
manifest for Angular builds.

| Check on 2026-12-22 | Evidence |
| --- | --- |
| Unit and package tests | Vitest rendered the invitation. The installed package checked branding, version and embedded assets. All 81 CI adapter tests passed. |
| Local Go monolith | Extracted each Compose production nginx image's web files and served them through the isolated E2E nginx with the same healthy Go server. Angular opened the login screen and React changed the count from 4 to 5 to 4 at 1280 and 390 CSS pixels in headless Chrome. The demo users endpoint returned 200. The dev synchronizer also produced the React document. |
| Phone | Installed the debug Templates APK alongside MyScoutee. The 360 px Android WebView joined and left the hike. The final package added the license file without changing the displayed files. |
| Android and Huawei | Local debug tests and APK byte comparisons passed for both builds. A clean checkout also built the web archive and unsigned Android production APK and verified all six web files. Huawei push and store signing were outside this test. |
| iOS | Prepared both template web bundles with a test icon. The six configuration tests and four bridge tests passed per framework. A native simulator build requires macOS and Xcode. |
