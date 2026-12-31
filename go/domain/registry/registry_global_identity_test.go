package registry

import (
	"encoding/json"
	"github.com/fssrepository/myscoutee-backend/go/internal/testhttp"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"net/http"
	"testing"
)

func identityEvent(s *Signer, action string) p.GlobalIdentityEvent {
	e := p.GlobalIdentityEvent{EventIndex: 1, EventID: "event_0123456789", Action: action, DeploymentID: depID, Period: stamp[:7], AggregateCommitment: hash, ReportedCount: 4, DeduplicatedCount: 3, AcceptedAt: stamp, PreviousEventHash: p.ZeroHash, RegistryScope: scope, RegistryKeyID: keyID(s)}
	e.EventHash = p.Digest(p.GlobalIdentityEventHashMessage(e))
	e.Signature = s.Sign(p.GlobalIdentityEventReceiptMessage(e))
	return e
}
func TestIdentityEvent(t *testing.T) {
	n, s := registryNetwork(t)
	if !ValidIdentityToken(IdentityToken("identity_")) || ValidIdentityToken("?") {
		t.Fatal("token")
	}
	valid := identityEvent(s, p.GlobalIdentityActionLink)
	for i, change := range []func(*p.GlobalIdentityEvent){
		func(v *p.GlobalIdentityEvent) { v.EventIndex = 0 },
		func(v *p.GlobalIdentityEvent) { v.Action = "" },
		func(v *p.GlobalIdentityEvent) { v.DeploymentID = "" },
		func(v *p.GlobalIdentityEvent) { v.RegistryScope = "" },
		func(v *p.GlobalIdentityEvent) { v.RegistryKeyID = "" },
		func(v *p.GlobalIdentityEvent) { v.DeduplicatedCount = -1 },
		func(v *p.GlobalIdentityEvent) { v.ReportedCount = 2 },
		func(v *p.GlobalIdentityEvent) { v.AggregateCommitment = "" },
		func(v *p.GlobalIdentityEvent) { v.EventID = "" },
		func(v *p.GlobalIdentityEvent) { v.Period = "" },
		func(v *p.GlobalIdentityEvent) { v.PreviousEventHash = "" },
		func(v *p.GlobalIdentityEvent) { v.AcceptedAt = "" },
		func(v *p.GlobalIdentityEvent) { v.EventHash = "" },
		func(v *p.GlobalIdentityEvent) { v.Signature = "" },
	} {
		v := valid
		change(&v)
		if err := n.VerifyIdentityEvent(v, valid.Action); err != ErrProtocol {
			t.Fatal(i, err)
		}
	}

}
func TestMutateIdentity(t *testing.T) {
	n, s := registryNetwork(t)
	link := p.GlobalIdentityLinkRequest{PayloadHash: hash, IdempotencyKey: "link_12345678"}
	change := p.GlobalIdentityLinkActionRequest{PayloadHash: hash, IdempotencyKey: "change_12345678"}
	mutate := func(action string) (p.GlobalIdentityMutationResponse, error) {
		return n.MutateIdentity(t.Context(), action, link, change)
	}
	if _, err := mutate(p.GlobalIdentityActionLink); err == nil {
		t.Fatal("offline")
	}
	n.http.Transport = response(struct{}{})
	if _, err := mutate(p.GlobalIdentityActionLink); err != ErrProtocol {
		t.Fatal(err)
	}
	e := identityEvent(s, p.GlobalIdentityActionLink)
	valid := p.GlobalIdentityMutationResponse{ProtocolVersion: p.Version, RegistryScope: scope, RegistryPublicKey: s.PublicKey, Event: e, Link: p.GlobalIdentityLink{LinkID: linkID, DeploymentID: depID, LatestEventIndex: 1, LatestEventHash: e.EventHash}, Duplicate: true}
	for i, change := range []func(*p.GlobalIdentityMutationResponse){
		func(v *p.GlobalIdentityMutationResponse) { v.ProtocolVersion = "" },
		func(v *p.GlobalIdentityMutationResponse) { v.RegistryScope = "" },
		func(v *p.GlobalIdentityMutationResponse) { v.RegistryPublicKey = "" },
		func(v *p.GlobalIdentityMutationResponse) { v.Link.LinkID = "" },
		func(v *p.GlobalIdentityMutationResponse) { v.Link.DeploymentID = "" },
		func(v *p.GlobalIdentityMutationResponse) { v.Link.LatestEventIndex = 2 },
		func(v *p.GlobalIdentityMutationResponse) { v.Link.LatestEventHash = "" },
	} {
		v := valid
		change(&v)
		if err := n.VerifyIdentityReceipt(v, e.Action); err != ErrProtocol {
			t.Fatal(i, err)
		}
	}

	for _, action := range []string{p.GlobalIdentityActionLink, p.GlobalIdentityActionUnlink} {
		valid.Event = identityEvent(s, action)
		valid.Link.LatestEventHash = valid.Event.EventHash
		var lastNonce string
		n.http.Transport = testhttp.Handler(func(w http.ResponseWriter, r *http.Request) {
			var envelope p.GlobalIdentityLinkRequest
			path, key := p.GlobalIdentityLinkPath, link.IdempotencyKey
			if action != p.GlobalIdentityActionLink {
				path, key = p.GlobalIdentityLinkActionPath, change.IdempotencyKey
			}
			if json.NewDecoder(r.Body).Decode(&envelope) != nil || r.URL.Path != path || envelope.IdempotencyKey != key || envelope.PayloadHash != hash || envelope.Nonce == lastNonce || envelope.Signature == "" {
				t.Fatal(r.URL, envelope)
			}
			lastNonce = envelope.Nonce
			response(valid)(w, r)
		})
		for range 2 {
			if got, err := mutate(action); err != nil || !got.Duplicate || got.Event != valid.Event {
				t.Fatal(got, err)
			}
		}
	}
}
func signPresence(s *Signer, v *p.GlobalIdentityPresenceBatchResponse) {
	msg := p.GlobalIdentityPresenceChunkReceiptMessage(*v)
	v.ReceiptHash = p.Digest(msg)
	v.ReceiptSignature = s.Sign(msg)
}
func TestIdentityPresence(t *testing.T) {
	n, s := registryNetwork(t)
	ctx := t.Context()
	q := p.GlobalIdentityPresenceBatchRequest{IdempotencyKey: "key_12345678", SubmissionID: "submission_12345678", Period: stamp[:7], Revision: 1, ChunkCount: 2, TotalCommitmentCount: 2, ReportedQMAUCount: 3, CommitmentSetHash: hash, PayloadHash: hash}
	n.SignPresence(&q)
	if q.Timestamp == "" || q.Nonce == "" || q.Signature == "" {
		t.Fatal(q)
	}
	if _, err := n.SubmitPresence(ctx, q); err == nil {
		t.Fatal("offline")
	}
	for _, v := range []map[string]bool{{}, {"complete": false}} {
		n.http.Transport = response(v)
		if _, err := n.SubmitPresence(ctx, q); err != ErrProtocol {
			t.Fatal(err)
		}
	}
	valid := p.GlobalIdentityPresenceBatchResponse{ProtocolVersion: p.Version, RegistryScope: scope, SubmissionID: q.SubmissionID, DeploymentID: depID, Period: q.Period, Revision: 1, ChunkCount: 2, ReceivedChunkCount: 1, TotalCommitmentCount: 2, CommitmentSetHash: hash, RequestHash: hash, PayloadHash: hash, AcceptedAt: stamp, RegistryKeyID: n.keyID(), RegistryPublicKey: s.PublicKey, Duplicate: true}
	signPresence(s, &valid)
	n.http.Transport = response(valid)
	hashes := []string{p.ZeroHash, hash}
	if r, err := n.SubmitPresence(ctx, q); err != nil || !r.Duplicate || r.Complete || n.VerifyPresence(q, hashes, r) != nil {
		t.Fatal(r, err)
	}
	for i, change := range []func(*p.GlobalIdentityPresenceBatchResponse){
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.ProtocolVersion = "" },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.RegistryScope = "" },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.DeploymentID = "" },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.SubmissionID = "" },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.Period = "" },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.Revision++ },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.ChunkIndex++ },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.ChunkCount++ },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.ReceivedChunkCount = 0 },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.ReceivedChunkCount = 3 },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.TotalCommitmentCount++ },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.CommitmentSetHash = "" },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.RequestHash = "" },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.PayloadHash = "" },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.RegistryKeyID = "" },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.RegistryPublicKey = "" },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.Complete = true },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.AcceptedAt = "" },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.ReceiptHash = "" },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.ReceiptSignature = "" },
	} {
		v := valid
		change(&v)
		if err := n.VerifyPresence(q, hashes, v); err != ErrProtocol {
			t.Fatal(i, err)
		}
	}

	reject := func(i int, v p.GlobalIdentityPresenceBatchResponse) {
		t.Helper()
		signPresence(s, &v)
		if err := n.VerifyPresence(q, hashes, v); err != ErrProtocol {
			t.Fatal(i, err)
		}
	}
	for i, change := range []func(*p.GlobalIdentityPresenceBatchResponse){
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.BatchID = batchID },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.LinkedCount = 1 },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.UnlinkedCount = 1 },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.Event = &p.GlobalIdentityEvent{} },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.Snapshot = &p.GlobalIdentityDedupSnapshot{} },
	} {
		v := valid
		change(&v)
		reject(i, v)
	}

	e := identityEvent(s, p.GlobalIdentityActionPresence)
	snap := p.GlobalIdentityDedupSnapshot{ProtocolVersion: p.Version, RegistryScope: scope, Period: q.Period, Revision: 1, LinkedObservationCount: 3, GloballyUniqueLinkedCount: 2, UnlinkedQMAUCount: 1, CoveredDeploymentCount: 2, ReportedQMAUCount: 4, DeduplicatedNetworkQMAU: 3, DuplicateReduction: 1, ThroughEventIndex: 1, ThroughEventHash: e.EventHash, GeneratedAt: stamp, AggregateCommitment: hash}
	valid.Complete = true
	valid.ReceivedChunkCount = 2
	valid.LinkedCount = 2
	valid.UnlinkedCount = 1
	valid.BatchID = batchID
	valid.Event = &e
	valid.Snapshot = &snap
	signPresence(s, &valid)
	if err := n.VerifyPresence(q, hashes, valid); err != nil {
		t.Fatal(err)
	}
	for i, change := range []func(*p.GlobalIdentityPresenceBatchResponse){
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.Event = nil },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.Snapshot = nil },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.LinkedCount = 0 },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.UnlinkedCount = 0 },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.BatchID = "" },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.Event = &p.GlobalIdentityEvent{} },
		func(v *p.GlobalIdentityPresenceBatchResponse) { v.Event = &p.GlobalIdentityEvent{Period: q.Period} },
	} {
		v := valid
		change(&v)
		reject(i, v)
	}

	for i, change := range []func(*p.GlobalIdentityDedupSnapshot){
		func(v *p.GlobalIdentityDedupSnapshot) { v.ProtocolVersion = "" },
		func(v *p.GlobalIdentityDedupSnapshot) { v.RegistryScope = "" },
		func(v *p.GlobalIdentityDedupSnapshot) { v.Period = "" },
		func(v *p.GlobalIdentityDedupSnapshot) { v.Revision = 0 },
		func(v *p.GlobalIdentityDedupSnapshot) { v.LinkedObservationCount = -1 },
		func(v *p.GlobalIdentityDedupSnapshot) { v.GloballyUniqueLinkedCount = -1 },
		func(v *p.GlobalIdentityDedupSnapshot) { v.UnlinkedQMAUCount = -1 },
		func(v *p.GlobalIdentityDedupSnapshot) { v.CoveredDeploymentCount = 0 },
		func(v *p.GlobalIdentityDedupSnapshot) { v.ReportedQMAUCount++ },
		func(v *p.GlobalIdentityDedupSnapshot) { v.DeduplicatedNetworkQMAU++ },
		func(v *p.GlobalIdentityDedupSnapshot) { v.LinkedObservationCount++ },
		func(v *p.GlobalIdentityDedupSnapshot) { v.GloballyUniqueLinkedCount++ },
		func(v *p.GlobalIdentityDedupSnapshot) { v.DuplicateReduction++ },
		func(v *p.GlobalIdentityDedupSnapshot) { v.ThroughEventIndex++ },
		func(v *p.GlobalIdentityDedupSnapshot) { v.ThroughEventHash = "" },
		func(v *p.GlobalIdentityDedupSnapshot) { v.GeneratedAt = "" },
		func(v *p.GlobalIdentityDedupSnapshot) { v.AggregateCommitment = "" },
	} {
		v := snap
		change(&v)
		r := valid
		r.Snapshot = &v
		reject(i, r)
	}

}
