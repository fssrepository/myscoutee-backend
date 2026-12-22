# MyScoutee release checklist

## MSC-141 · 1.6.0 release

See the [release notes](releases/v1.6.0.md) for completed work and
[Dating Lite on Go](frontend-sharing.md#msc-13906--dating-lite-on-go) for
the earlier verification results.

- [ ] **141.01** Verify the published web bundle, server binary, unsigned APKs,
  image digests, signed update inventories and migration archives for both products.
- [ ] **141.02** Back up Netcup and run the scripted Backend update.
  Verify both schema versions, service readiness and the public Angular build.
- [ ] **141.03** After the owner signs the published APK, install it over
  build 7 on the test device. The owner checks native Firebase sign-in and
  push delivery. Keep APK and Play notifications independent. Advertise a
  build only after it is available to everyone on its channel. Check the
  Play update destination after store publication.
