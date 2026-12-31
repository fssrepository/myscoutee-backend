package registry

import (
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"path/filepath"
	"testing"
)

func TestVerifyReporting(t *testing.T) {
	n, s := registryNetwork(t)
	check := func() error { return n.VerifyReporting(p.Version, n.keyID(), n.signer.Fingerprint, batchID) }
	if n.VerifyReporting("", n.keyID(), "", "") != ErrState || n.VerifyReporting(p.Version, "", "", "") != ErrState || n.VerifyReporting(p.Version, n.keyID(), "", "") != ErrState || check() != ErrState {
		t.Fatal("missing installation")
	}
	b := installation(s, n.state.installationRequest())
	n.state.Installation = &b
	if n.VerifyReporting(p.Version, n.keyID(), n.signer.Fingerprint, "") != ErrState || check() != ErrState {
		t.Fatal("missing receipt")
	}
	b.Receipt.LedgerIndex = 0
	if check() != ErrState {
		t.Fatal("invalid receipt")
	}
	b.Receipt.LedgerIndex = 1
	if n.store.installation(&b, false) != nil || check() != nil {
		t.Fatal("receipt mismatch")
	}
	b.Duplicate = true
	if check() != ErrState {
		t.Fatal("different receipt")
	}
	putFile(t, filepath.Join(n.store.dir, "receipts", "installation-test-"+batchID+".json"), nil)
	if check() != ErrState {
		t.Fatal("corrupt receipt")
	}
}
func TestSubmitMAU(t *testing.T) {
	ctx := t.Context()
	n, s := registryNetwork(t)
	q := p.BatchRequest{ProtocolVersion: p.Version, DeploymentID: depID, RegistryScope: scope, IdempotencyKey: MeasurementKey(), Period: "2026-03", QualifiedMAUCount: 3, CommitmentHash: hash, Revision: 1, PayloadHash: hash, Kind: p.QualifiedMAUKind, RulesetVersion: p.QualifiedMAURuleset}
	n.SignMAU(&q)
	if q.Signature == "" || q.Nonce == "" || !utc(q.Timestamp) {
		t.Fatal("signature")
	}
	if _, err := n.SubmitMAU(ctx, q); err == nil {
		t.Fatal("unavailable")
	}
	r := p.MAUReceipt{LedgerIndex: 1, RegistryScope: scope, RegistryKeyID: n.keyID(), RegistryPublicKey: s.PublicKey, Period: q.Period, Kind: q.Kind, RulesetVersion: q.RulesetVersion, QualifiedMAUCount: 3, CommitmentHash: hash, Revision: 1, BatchHash: hash, PreviousEntryHash: p.ZeroHash, AcceptedAt: stamp, CheckpointDate: stamp[:10]}
	r.EntryHash = p.Digest(p.LedgerEntryMessage(p.LedgerEntry{ProtocolVersion: p.Version, RegistryScope: scope, LedgerIndex: 1, EntryType: p.QualifiedMAUEntryType, DeploymentID: depID, BatchID: batchID, Kind: q.Kind, Period: q.Period, RulesetVersion: q.RulesetVersion, QualifiedMAUCount: 3, BatchHash: hash, PreviousEntryHash: p.ZeroHash, AcceptedAt: stamp}))
	r.Signature = s.Sign(p.QualifiedMAUReceiptMessage(p.Version, scope, batchID, depID, 1, r.EntryHash, p.ZeroHash, hash, q.Period, q.RulesetVersion, 3, hash, 1, "", stamp, stamp[:10], n.keyID()))
	valid := p.BatchResponse{ProtocolVersion: p.Version, RegistryScope: scope, BatchID: batchID, DeploymentID: depID, IdempotencyKey: q.IdempotencyKey, Receipt: r}
	n.http.Transport = response(valid)
	if got, err := n.SubmitMAU(ctx, q); err != nil || got != valid {
		t.Fatal(err)
	}
	for i, change := range []func(*p.BatchResponse){
		func(v *p.BatchResponse) { v.Receipt.AcceptedAt = "" },
		func(v *p.BatchResponse) { v.Receipt.CheckpointDate = "" },
		func(v *p.BatchResponse) { v.ProtocolVersion = "" },
		func(v *p.BatchResponse) { v.RegistryScope = "" },
		func(v *p.BatchResponse) { v.BatchID = "" },
		func(v *p.BatchResponse) { v.DeploymentID = "" },
		func(v *p.BatchResponse) { v.IdempotencyKey = "" },
		func(v *p.BatchResponse) { v.Receipt.RegistryScope = "" },
		func(v *p.BatchResponse) { v.Receipt.LedgerIndex = 0 },
		func(v *p.BatchResponse) { v.Receipt.QualifiedMAUCount = 0 },
		func(v *p.BatchResponse) { v.Receipt.Kind = "" },
		func(v *p.BatchResponse) { v.Receipt.RulesetVersion = "" },
		func(v *p.BatchResponse) { v.Receipt.Period = "" },
		func(v *p.BatchResponse) { v.Receipt.CommitmentHash = "" },
		func(v *p.BatchResponse) { v.Receipt.Revision = 0 },
		func(v *p.BatchResponse) { v.Receipt.SupersedesBatchID = "old" },
		func(v *p.BatchResponse) { v.Receipt.BatchHash = "" },
		func(v *p.BatchResponse) { v.Receipt.PreviousEntryHash = "" },
		func(v *p.BatchResponse) { v.Receipt.RegistryKeyID = "" },
		func(v *p.BatchResponse) { v.Receipt.RegistryPublicKey = "" },
		func(v *p.BatchResponse) { v.Receipt.EntryHash = "" },
		func(v *p.BatchResponse) { v.Receipt.Signature = "" },
	} {
		v := valid
		change(&v)
		if n.VerifyMAU(q, v) != ErrProtocol {
			t.Fatal(i)
		}
	}

}
func TestRevenueReceipt(t *testing.T) {
	ctx := t.Context()
	n, s := registryNetwork(t)
	q := p.RevenueBatchRequest{ProtocolVersion: p.Version, DeploymentID: depID, RegistryScope: scope, Kind: "revenue", IdempotencyKey: "revenue1", Period: stamp[:7], Revision: 1, RulesetVersion: "rules", CommissionRateBasisPoints: 100, PayloadHash: hash}
	n.SignRevenue(&q)
	if q.Signature == "" || q.Nonce == "" || !utc(q.Timestamp) {
		t.Fatal("signature")
	}
	if _, err := n.SubmitRevenue(ctx, q); err == nil {
		t.Fatal("unavailable")
	}
	for _, out := range []any{struct{}{}, map[string]bool{"duplicate": false}} {
		n.http.Transport = response(out)
		if _, err := n.SubmitRevenue(ctx, q); err != ErrProtocol {
			t.Fatal(err)
		}
	}
	id := "rev" + batchID
	r := p.RevenueReceipt{AcceptedAt: stamp, CheckpointDate: stamp[:10], LedgerIndex: 1, Kind: q.Kind, Period: q.Period, Revision: 1, RulesetVersion: q.RulesetVersion, CommissionRateBasisPoints: 100, RegistryScope: scope, RegistryKeyID: n.keyID(), RegistryPublicKey: s.PublicKey, EntryHash: hash, PreviousEntryHash: p.ZeroHash, BatchHash: hash}
	r.Signature = s.Sign(p.RevenueReceiptMessage(p.Version, scope, id, depID, 1, hash, p.ZeroHash, hash, r.Kind, r.Period, 1, "", r.RulesetVersion, 100, 0, stamp, r.CheckpointDate, n.keyID()))
	valid := p.RevenueBatchResponse{ProtocolVersion: p.Version, RegistryScope: scope, BatchID: id, DeploymentID: depID, IdempotencyKey: q.IdempotencyKey, Receipt: r}
	n.http.Transport = response(valid)
	if got, err := n.SubmitRevenue(ctx, q); err != nil || got.Receipt.Signature != r.Signature {
		t.Fatal(err)
	}
	for i, change := range []func(*p.RevenueBatchResponse){
		func(v *p.RevenueBatchResponse) { v.Receipt.AcceptedAt = "" },
		func(v *p.RevenueBatchResponse) { v.Receipt.CheckpointDate = "" },
		func(v *p.RevenueBatchResponse) { v.BatchID = "" },
		func(v *p.RevenueBatchResponse) { v.ProtocolVersion = "" },
		func(v *p.RevenueBatchResponse) { v.RegistryScope = "" },
		func(v *p.RevenueBatchResponse) { v.DeploymentID = "" },
		func(v *p.RevenueBatchResponse) { v.IdempotencyKey = "" },
		func(v *p.RevenueBatchResponse) { v.Receipt.RegistryScope = "" },
		func(v *p.RevenueBatchResponse) { v.Receipt.LedgerIndex = 0 },
		func(v *p.RevenueBatchResponse) { v.Receipt.Kind = "" },
		func(v *p.RevenueBatchResponse) { v.Receipt.Period = "" },
		func(v *p.RevenueBatchResponse) { v.Receipt.Revision = 0 },
		func(v *p.RevenueBatchResponse) { v.Receipt.SupersedesBatchID = "old" },
		func(v *p.RevenueBatchResponse) { v.Receipt.RulesetVersion = "" },
		func(v *p.RevenueBatchResponse) { v.Receipt.CommissionRateBasisPoints = 0 },
		func(v *p.RevenueBatchResponse) { v.Receipt.CurrencyCount = 1 },
		func(v *p.RevenueBatchResponse) { v.Receipt.RegistryKeyID = "" },
		func(v *p.RevenueBatchResponse) { v.Receipt.RegistryPublicKey = "" },
		func(v *p.RevenueBatchResponse) { v.Receipt.EntryHash = "" },
		func(v *p.RevenueBatchResponse) { v.Receipt.PreviousEntryHash = "" },
		func(v *p.RevenueBatchResponse) { v.Receipt.BatchHash = "" },
		func(v *p.RevenueBatchResponse) { v.Receipt.Signature = "" },
	} {
		v := valid
		change(&v)
		n.http.Transport = response(v)
		if _, err := n.SubmitRevenue(ctx, q); err != ErrProtocol {
			t.Fatal(i, err)
		}
	}

}
