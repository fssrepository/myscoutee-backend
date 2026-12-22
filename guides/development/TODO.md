# MyScoutee release checklist

## MSC-141 · 1.6.0 release

See the [release notes](releases/v1.6.0.md) for completed work and
[Dating Lite on Go](frontend-sharing.md#msc-13906--dating-lite-on-go) for
the earlier verification results.

- [ ] **141.01** Verify the published web bundle, server binary, unsigned APKs,
  image digests, signed update inventories and migration archives for both products.
- [ ] **141.02** Back up Netcup and run the scripted Backend update.
  Verify both schema versions, service readiness and the public Angular build.
- [ ] **141.03** Test Android in two stages.
  - [x] Before signing, check package IDs, build numbers, absence of signatures,
    APK contents and both registry downloads against the tagged web releases.
  - [ ] Before release signing, use the test build for a device smoke test.
    Preserve the existing installation and its data.
  - [ ] After the owner signs build 8, verify the in-place update from build 7.
    The owner checks native Firebase sign-in and push delivery.
  - [ ] Advertise each build only after it becomes available on that channel.
    Verify the Play update destination after store publication.
