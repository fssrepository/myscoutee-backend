package registry

import (
	"encoding/base64"
	"github.com/fssrepository/myscoutee-backend/go/internal/testhttp"
	"github.com/fssrepository/myscoutee-base/server/go/domain/platform/api"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func releaseManifest(t *testing.T, s *Signer) api.UpdateManifest {
	t.Helper()
	der, err := base64.StdEncoding.DecodeString(s.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	m := api.UpdateManifest{ManifestVersion: api.ManifestVersion, ReleaseVersion: "2.0.0", Channel: "stable", PublishedAt: stamp, MinimumCompatibleVersion: "1.0.0", MaximumCompatibleVersion: "2.0.0", ArtifactURL: endpoint + "/app.deb", ArtifactSizeBytes: new(int64(18)), ArtifactSha256: hash, PackageSigningKeyID: api.SigningKeyID(der), ReleaseNotesURL: endpoint + "/notes", BackupRequired: new(bool), ExpectedDowntimeSeconds: new(int64), Status: "AVAILABLE"}
	payload, err := m.ReleasePackage()
	if err != nil {
		t.Fatal(err)
	}
	m.PackageSignature = s.Sign(payload)
	return m
}
func TestPackageVerifier(t *testing.T) {
	if _, err := packageSigningKeyID(struct{}{}); err != ErrState {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "key")
	if _, err := packageVerifier(dir); err != ErrState {
		t.Fatal(err)
	}
	if v, err := packageVerifier(path); err != nil || v.key != nil {
		t.Fatal(v, err)
	}
	for _, data := range [][]byte{{1}, make([]byte, 4097)} {
		putFile(t, path, data)
		if _, err := packageVerifier(path); err != ErrState {
			t.Fatal(err)
		}
	}
	s := testSigner(t)
	der, _ := base64.StdEncoding.DecodeString(s.PublicKey)
	putFile(t, path, der)
	verifier, err := packageVerifier(path)
	if err != nil {
		t.Fatal(err)
	}
	m := releaseManifest(t, s)
	if dto, h, err := verifier.manifest(&m, stamp); err != nil || h == p.ZeroHash || !dto.PackageSignatureVerified || !dto.PackageSigningKeyMatches || !dto.PackageSigningKeyConfigured {
		t.Fatal(dto, h, err)
	}
	m.PackageSignature = s.Sign(nil)
	if dto, _, err := verifier.manifest(&m, stamp); err != nil || dto.PackageSignatureVerified {
		t.Fatal(dto, err)
	}
	m = releaseManifest(t, testSigner(t))
	if dto, _, err := verifier.manifest(&m, stamp); err != nil || dto.PackageSigningKeyMatches {
		t.Fatal(dto, err)
	}
}
func TestReleaseMetadata(t *testing.T) {
	var verifier releaseVerifier
	valid := releaseManifest(t, testSigner(t))
	for i, change := range []func(*api.UpdateManifest){
		func(v *api.UpdateManifest) { v.ManifestVersion = "" },
		func(v *api.UpdateManifest) { v.ReleaseVersion = "a" },
		func(v *api.UpdateManifest) { v.MinimumCompatibleVersion = "a" },
		func(v *api.UpdateManifest) { v.MaximumCompatibleVersion = "a" },
		func(v *api.UpdateManifest) { v.MinimumCompatibleVersion = "3.0.0" },
		func(v *api.UpdateManifest) { v.Channel = "!" },
		func(v *api.UpdateManifest) { v.PublishedAt = "" },
		func(v *api.UpdateManifest) { v.ArtifactURL = "%" },
		func(v *api.UpdateManifest) { v.ArtifactURL = "http://host/file.deb" },
		func(v *api.UpdateManifest) { v.ArtifactURL = endpoint },
		func(v *api.UpdateManifest) { v.ArtifactSizeBytes = nil },
		func(v *api.UpdateManifest) { v.ArtifactSizeBytes = new(int64) },
		func(v *api.UpdateManifest) { v.ArtifactSizeBytes = new(int64(17179869185)) },
		func(v *api.UpdateManifest) { v.ArtifactSha256 = "" },
		func(v *api.UpdateManifest) { v.PackageSigningKeyID = "" },
		func(v *api.UpdateManifest) { v.PackageSignature = "?" },
		func(v *api.UpdateManifest) { v.PackageSignature = "AQ==" },
		func(v *api.UpdateManifest) { v.ReleaseNotesURL = "?" },
		func(v *api.UpdateManifest) { v.BackupRequired = nil },
		func(v *api.UpdateManifest) { v.ExpectedDowntimeSeconds = nil },
		func(v *api.UpdateManifest) { v.ExpectedDowntimeSeconds = new(int64(-1)) },
		func(v *api.UpdateManifest) { v.ExpectedDowntimeSeconds = new(int64(86401)) },
		func(v *api.UpdateManifest) { v.Status = "" },
		func(v *api.UpdateManifest) { v.SupersededByVersion = "3.0.0" },
		func(v *api.UpdateManifest) { v.RevocationReason = "x" },
		func(v *api.UpdateManifest) { v.SupersedesVersion = "bad" },
		func(v *api.UpdateManifest) { v.SupersedesVersion = v.ReleaseVersion },
		func(v *api.UpdateManifest) { v.Status = "SUPERSEDED"; v.SupersedesVersion = "x" },
		func(v *api.UpdateManifest) { v.Status = "SUPERSEDED"; v.RevocationReason = "x" },
		func(v *api.UpdateManifest) { v.Status = "SUPERSEDED" },
		func(v *api.UpdateManifest) { v.Status = "REVOKED"; v.SupersedesVersion = "x" },
		func(v *api.UpdateManifest) { v.Status = "REVOKED"; v.SupersededByVersion = "x" },
		func(v *api.UpdateManifest) { v.Status = "REVOKED" },
		func(v *api.UpdateManifest) { v.Status = "REVOKED"; v.RevocationReason = strings.Repeat("x", 1001) },
		func(v *api.UpdateManifest) { v.Status = "REVOKED"; v.RevocationReason = "x\n" },
	} {
		v := valid
		change(&v)
		if _, _, err := verifier.manifest(&v, stamp); err != ErrProtocol {
			t.Fatal(i, err)
		}
	}

	for i, change := range []func(*api.UpdateManifest){
		func(v *api.UpdateManifest) { v.SupersedesVersion = "1.0.0" },
		func(v *api.UpdateManifest) { v.Status = "SUPERSEDED"; v.SupersededByVersion = "3.0.0" },
		func(v *api.UpdateManifest) { v.Status = "REVOKED"; v.RevocationReason = "withdrawn" },
	} {
		v := valid
		change(&v)
		if dto, _, err := verifier.manifest(&v, stamp); err != nil || dto.Status != v.Status || dto.PackageSigningKeyConfigured {
			t.Fatal(i, dto, err)
		}
	}

}

const noticePrefix = "myscoutee-registry-announcement-cursor-v1\n"

func noticeSnapshot(s *Signer) p.AnnouncementSnapshot {
	v := p.AnnouncementSnapshot{SnapshotID: "annsnap_0123456789abcdef0123456789abcdef", AsOf: stamp, ThroughSequence: 5, AnnouncementHeadHash: hash, CreatedAt: stamp, RegistryScope: scope, RegistryKeyID: keyID(s)}
	signNotices(s, &v)
	return v
}
func signNotices(s *Signer, v *p.AnnouncementSnapshot) {
	v.SnapshotHash = p.Digest(p.AnnouncementSnapshotHashMessage(*v))
	v.Signature = s.Sign(p.AnnouncementSnapshotReceiptMessage(*v))
}
func notice(s *Signer, seq int64) announcement {
	v := p.AnnouncementEntry{ProtocolVersion: p.Version, RegistryScope: scope, Sequence: seq, AnnouncementID: "ann_0123456789abcdef0123456789abcdef", PublicationID: "publication_123", Kind: "GENERAL", Severity: "INFO", PublishedAt: stamp, AcceptedAt: stamp, RegistryKeyID: keyID(s), PreviousAnnouncementHash: p.ZeroHash, TitleKey: "key", UpdateManifestHash: p.ZeroHash, Localizations: []p.AnnouncementLocalization{{Locale: "hu", Title: "Title", Body: "Body"}}, Links: []p.AnnouncementLink{{Relation: "notes", URL: endpoint}}}
	v.ContentHash = p.Digest(p.AnnouncementContentMessage(v.TitleKey, v.BodyKey, v.Localizations))
	v.LinksHash = p.Digest(p.AnnouncementLinksMessage(v.Links))
	v.AnnouncementHash = p.Digest(p.AnnouncementEntryMessage(v))
	v.Signature = s.Sign(p.AnnouncementReceiptMessage(v))
	return announcement{AnnouncementEntry: v}
}
func TestAnnouncementCursor(t *testing.T) {
	n, s := registryNetwork(t)
	q := AnnouncementQuery{}
	valid := noticeSnapshot(s)
	c := announcementCursor{valid, 1, 1}
	for i, change := range []func(*p.AnnouncementSnapshot){
		func(v *p.AnnouncementSnapshot) { v.Kind = "UPDATE" },
		func(v *p.AnnouncementSnapshot) { v.Severity = "NOTICE" },
		func(v *p.AnnouncementSnapshot) { v.Channel = "stable" },
		func(v *p.AnnouncementSnapshot) { v.IncludeExpired = true },
		func(v *p.AnnouncementSnapshot) { v.SnapshotID = "" },
		func(v *p.AnnouncementSnapshot) { v.AsOf = "" },
		func(v *p.AnnouncementSnapshot) { v.ThroughSequence = -1 },
		func(v *p.AnnouncementSnapshot) { v.AnnouncementHeadHash = "" },
		func(v *p.AnnouncementSnapshot) { v.CreatedAt = "" },
	} {
		v := valid
		change(&v)
		if q.matches(v) {
			t.Fatal(i)
		}
	}

	for i, change := range []func(*p.AnnouncementSnapshot){
		func(v *p.AnnouncementSnapshot) { v.SnapshotID = "" },
		func(v *p.AnnouncementSnapshot) { v.AsOf = "" },
		func(v *p.AnnouncementSnapshot) { v.ThroughSequence = 4 },
		func(v *p.AnnouncementSnapshot) { v.AnnouncementHeadHash = "" },
		func(v *p.AnnouncementSnapshot) { v.CreatedAt = "" },
	} {
		v := valid
		change(&v)
		if c.matches(v) {
			t.Fatal(i)
		}
	}

	for _, raw := range []string{"?", signedCursor(t, s, "", c), signedCursor(t, s, noticePrefix, 1)} {
		if _, err := n.announcementCursor(q, raw); err != ErrInput {
			t.Fatal(raw)
		}
	}
	for i, change := range []func(*announcementCursor){
		func(v *announcementCursor) { v.Version = 0 },
		func(v *announcementCursor) { v.After = 0 },
		func(v *announcementCursor) { v.After = 6 },
		func(v *announcementCursor) { v.Kind = "UPDATE" },
	} {
		v := c
		change(&v)
		if _, err := n.announcementCursor(q, signedCursor(t, s, noticePrefix, v)); err != ErrInput {
			t.Fatal(i)
		}
	}

}
func TestAnnouncementEntry(t *testing.T) {
	n, s := registryNetwork(t)
	valid := notice(s, 2)
	for i, change := range []func(*announcement){
		func(v *announcement) { v.ProtocolVersion = "" },
		func(v *announcement) { v.RegistryScope = "" },
		func(v *announcement) { v.RegistryKeyID = "" },
		func(v *announcement) { v.AnnouncementID = "" },
		func(v *announcement) { v.PublicationID = "" },
		func(v *announcement) { v.Kind = "" },
		func(v *announcement) { v.Severity = "" },
		func(v *announcement) { v.PublishedAt = "" },
		func(v *announcement) { v.ExpiresAt = "?" },
		func(v *announcement) { v.AcceptedAt = "" },
		func(v *announcement) { v.Manifest = &api.UpdateManifest{} },
		func(v *announcement) { v.Kind = "UPDATE"; v.Manifest = &api.UpdateManifest{} },
		func(v *announcement) { v.UpdateManifestHash = hash },
		func(v *announcement) { v.ContentHash = "" },
		func(v *announcement) { v.LinksHash = "" },
		func(v *announcement) { v.PreviousAnnouncementHash = "" },
		func(v *announcement) { v.AnnouncementHash = "" },
		func(v *announcement) { v.Signature = "" },
	} {
		v := valid
		change(&v)
		if _, err := n.announcement(&v, releaseVerifier{}); err != ErrProtocol {
			t.Fatal(i, err)
		}
	}

	v := valid
	v.Kind = "UPDATE"
	v.ExpiresAt = stamp
	m := releaseManifest(t, s)
	v.Manifest = &m
	_, v.UpdateManifestHash, _ = releaseVerifier{}.manifest(&m, stamp)
	v.AnnouncementHash = p.Digest(p.AnnouncementEntryMessage(v.AnnouncementEntry))
	v.Signature = s.Sign(p.AnnouncementReceiptMessage(v.AnnouncementEntry))
	if item, err := n.announcement(&v, releaseVerifier{}); err != nil || item.UpdateManifest == nil || *item.ExpiresAt != stamp {
		t.Fatal(item, err)
	}
}
func TestAnnouncements(t *testing.T) {
	n, s := registryNetwork(t)
	ctx := t.Context()
	for _, q := range []AnnouncementQuery{{Kind: "bad"}, {Severity: "bad"}, {Channel: "\n"}, {Kind: "GENERAL", Channel: "stable"}, {Limit: new(int32(-1))}, {Cursor: "bad"}} {
		if _, err := n.Announcements(ctx, q); err != ErrInput {
			t.Fatal(q, err)
		}
	}
	for _, q := range []AnnouncementQuery{{}, {Kind: "SECURITY", Severity: "CRITICAL"}, {Kind: "MAINTENANCE", Severity: "WARNING"}, {Channel: "stable"}} {
		if _, err := n.Announcements(ctx, q); err == nil || err == ErrInput {
			t.Fatal(q, err)
		}
	}
	q := AnnouncementQuery{}
	valid := noticeSnapshot(s)
	out := map[string]any{}
	get := func() error { n.http.Transport = response(out); _, err := n.Announcements(ctx, q); return err }
	if get() != ErrProtocol {
		t.Fatal("missing items")
	}
	out["items"] = []announcement{}
	if get() != ErrProtocol {
		t.Fatal("missing count")
	}
	out["snapshot"] = map[string]int{"through_sequence": 5}
	if get() != ErrProtocol {
		t.Fatal("missing expiry")
	}
	for i, change := range []func(*p.AnnouncementSnapshot){
		func(v *p.AnnouncementSnapshot) { v.Kind = "UPDATE" },
		func(v *p.AnnouncementSnapshot) { v.RegistryScope = "" },
		func(v *p.AnnouncementSnapshot) { v.RegistryKeyID = "" },
		func(v *p.AnnouncementSnapshot) { v.SnapshotHash = "" },
		func(v *p.AnnouncementSnapshot) { v.Signature = "" },
	} {
		v := valid
		change(&v)
		out["snapshot"] = v
		if get() != ErrProtocol {
			t.Fatal(i)
		}
	}

	out["snapshot"] = valid
	bad := valid
	bad.ThroughSequence = 4
	mismatch := signedCursor(t, s, noticePrefix, announcementCursor{bad, 1, 1})
	for _, next := range []string{"bad", mismatch} {
		out["next_cursor"] = next
		if get() != ErrProtocol {
			t.Fatal(next)
		}
	}
	delete(out, "next_cursor")
	q.Cursor = mismatch
	if get() != ErrProtocol {
		t.Fatal("different snapshot")
	}
	q.Cursor = ""
	n.Config.PackageKey = t.TempDir()
	if get() != ErrState {
		t.Fatal("package key")
	}
	n.Config.PackageKey = filepath.Join(t.TempDir(), "missing")
	for i, items := range [][]announcement{{notice(s, 0)}, {notice(s, 6)}, {notice(s, 1), notice(s, 1)}, {{AnnouncementEntry: p.AnnouncementEntry{Sequence: 1}}}} {
		out["items"] = items
		if get() != ErrProtocol {
			t.Fatal(i)
		}
	}
	out["items"] = []announcement{notice(s, 2), notice(s, 1)}
	if err := get(); err != nil {
		t.Fatal(err)
	}
	if page, err := n.Announcements(ctx, q); err != nil || len(page.Items) != 2 || page.Items[0].Localizations[0].Locale != "hu" || page.Items[1].Links[0].URL != endpoint {
		t.Fatal(page, err)
	}
	valid.Kind = "UPDATE"
	valid.Severity = "NOTICE"
	valid.Channel = "stable"
	valid.IncludeExpired = true
	signNotices(s, &valid)
	q = AnnouncementQuery{Kind: "UPDATE", Severity: "NOTICE", Channel: "stable", IncludeExpired: true, Cursor: signedCursor(t, s, noticePrefix, announcementCursor{valid, 1, 4})}
	next := signedCursor(t, s, noticePrefix, announcementCursor{valid, 1, 2})
	n.http.Transport = testhttp.Handler(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("include_expired") != "true" || r.URL.Query().Get("cursor") != q.Cursor {
			t.Fatal(r.URL)
		}
		response(map[string]any{"snapshot": valid, "items": []announcement{}, "next_cursor": next})(w, r)
	})
	if page, err := n.Announcements(ctx, q); err != nil || page.NextCursor != next {
		t.Fatal(page, err)
	}
}
