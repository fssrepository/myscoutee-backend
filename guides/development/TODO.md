# MyScoutee release checklist

Allow roughly **5,000–10,000 credits** for manual testing, fixes, releases
and deployment, including Netcup. Adjust this estimate as the remaining
work becomes clearer.

Keep item numbers stable when priorities change. Check an item off after
the affected implementations pass their focused checks. Run deployment
profiles and npm builds one at a time.

## MSC-141 · 1.6.0 release

Use the normal release process for 1.6.0 after reviewing the
[MSC-139 verification results](frontend-sharing.md#msc-13906--dating-lite-on-go).
Record completed checks and remaining gaps in the release notes.

### Before publication

- [x] **141.04** Write and run at least 30 Go unit test cases for high-risk
  backend logic before 141.01. Cover payment ownership, gateway transitions,
  webhook validation, refunds and event membership rules. Use the Java unit
  tests as a reference. Test Template-specific rules separately. Run without
  a database, network services or containers. Keep end-to-end scenarios in
  the shared, language-independent E2E suite.
  Server `7e36e1b` passed 57 cases in 13 test functions. Invalid Barion
  IDs now return 400 before credential lookup, matching Java's
  `BarionPaymentProcessorSecurityTest`. Template `677860a` passed 8 cases
  in 2 functions covering the three behaviors in `SampleCardTest`.
- [x] **141.05** Write and run Go unit tests in Base for session identity,
  permissions, private media, account cleanup and chat privacy. Verify
  the shared code with both consumers before 141.01.
  Base `1249aae` passed 51 cases in 12 functions. The quota checks follow
  `UserLoginSessionServiceTest` and the permission checks follow
  `AccessControlServiceTest` and `MediaPolicyFactsTest`. All 116 new cases
  passed locally with and without `-race`. The affected packages passed
  `go vet`. The Java comparison covers the selected rules above.
- [x] **Backend packaging.** Localize the default chat moderation warning,
  regenerate the four language catalogs and rerun the seed audit.
- [x] **Template packaging.** Resolve shared chat and branding fixtures from
  the installed Base Angular package. Keep sample cards in the Template.
  Verify both products' 1.6.0 migration archives and checksums.
- [x] **141.06** Test the VMware upgrade before 141.01. Check the installed
  package and both database schemas. Take a complete backup and exercise
  the updater with the release candidate. Verify migration receipts,
  Go API health, the Angular entry point and the served build ID before
  publishing and deploying to Netcup.

### Release and deployment

- [ ] **141.01** Prepare the 1.6.0 release from the verified revisions.
  Replace snapshot locks with published dependencies. Verify the frontend and
  server releases against the pinned revisions. Confirm each app's origin
  and the frontend repository's `ANDROID_GOOGLE_SERVICES_BASE64`
  client configuration. Keep `ANDROID_SIGN` off on GitHub. Verify the
  unsigned APK in the calling repository's Maven registry and the web and
  Android files in the frontend owner's release. Both use the same version.
  Keep the template independent of the backend's Firebase project.
  Follow the [standard release process](releases/BUILDING.md). Publish the
  versioned packages to their registries, push and verify the Docker images,
  and publish the signed artifacts and update metadata on GitHub Releases.
  Publish the Base React example alongside the other Base packages.
  Keep `FRONTEND_FRAMEWORK` unset or set to `angular` for the application release.
  Run the frontend matrix once per release in its owning repository. Use
  the verified web and server packages for the backend. The Template builds
  its own web and server from the embedded sources.
  The owner signs the verified APK manually and handles store submission.
  Keep the unsigned APK out of update notifications. Advertise each build only after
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
