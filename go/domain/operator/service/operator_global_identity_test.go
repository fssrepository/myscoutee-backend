package service

import (
	"context"
	"maps"
	"reflect"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/registry"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const identityAt = "2025-01-03T11:00:00Z"
const identityMonth = "2025-02"

func userConsent() bson.M {
	return bson.M{"revisionId": "rev", "revisionVersion": int32(1), "acceptedAtIso": identityAt}
}
func activeIdentity() bson.M {
	e := userConsent()
	h, err := evidenceHash(e, "nonce")
	if err != nil {
		panic(err)
	}
	return bson.M{"_id": bson.NewObjectID(), "version": int64(0), "schemaVersion": 1, "registryScope": "example", "deploymentId": "deploy", "localUserId": "u", "status": "ACTIVE", "linkId": "link_test", "keyVersion": int64(1), "suite": p.GlobalIdentityVOPRFSuite, "consentVersion": p.GlobalIdentityConsentVersion, "networkIdentityCommitment": p.Digest([]byte("user")), "consentEvidence": e, "consentEvidenceNonce": "nonce", "consentEvidenceCommitment": h, "verifiedAt": identityAt, "activeFromPeriod": identityMonth, "latestEventIndex": int64(1), "latestEventHash": "event"}
}
func legacyIdentity() bson.M {
	d := activeIdentity()
	delete(d, "consentEvidence")
	d["consentEvidenceCommitment"], _ = identityDigest(evidenceDomain, p.GlobalIdentityConsentVersion, identityAt, "nonce")
	return d
}
func identityReceipt() p.GlobalIdentityMutationResponse {
	return p.GlobalIdentityMutationResponse{Link: readIdentityLink(activeIdentity()), Event: p.GlobalIdentityEvent{Action: p.GlobalIdentityActionLink, Period: identityMonth, EventIndex: 1, EventHash: "event", DeploymentID: "deploy"}}
}

type identityNetwork struct {
	*fakeNetwork
	result              p.GlobalIdentityMutationResponse
	evaluateErr, keyErr error
	key                 *registry.IdentityKey
	mutations           int
}

func newIdentityNetwork() *identityNetwork {
	return &identityNetwork{fakeNetwork: &fakeNetwork{}, result: identityReceipt(), key: &registry.IdentityKey{Version: 1}}
}
func (n *identityNetwork) VerifyIdentityReceipt(p.GlobalIdentityMutationResponse, string) error {
	return n.verifyErr
}
func (n *identityNetwork) EvaluateIdentity(context.Context, *registry.IdentityKey, string) (string, error) {
	return p.Digest([]byte("user")), n.evaluateErr
}
func (n *identityNetwork) CurrentIdentityKey(context.Context) (*registry.IdentityKey, error) {
	return n.key, n.keyErr
}
func (n *identityNetwork) MutateIdentity(_ context.Context, action string, _ p.GlobalIdentityLinkRequest, _ p.GlobalIdentityLinkActionRequest) (p.GlobalIdentityMutationResponse, error) {
	n.mutations++
	return n.result, n.requestErr
}

func TestIdentityConsent(t *testing.T) {
	ctx := t.Context()
	s := OperatorRegistry{}
	if _, err := evidenceHash(userConsent(), ""); err != registry.ErrState {
		t.Fatal(err)
	}
	if _, err := identityDigest("bad\n"); err == nil {
		t.Fatal("missing canonical field validation")
	}
	if err := s.validateEvidence(ctx, legacyIdentity(), "u"); err != nil {
		t.Fatal(err)
	}
	for _, step := range []bson.D{testdb.Failure(), opRows(), opRows(bson.M{})} {
		s, _ := operatorDB(t, nil, step)
		if err := s.validateEvidence(ctx, bson.M{}, "u"); err != registry.ErrState {
			t.Fatal(err)
		}
	}
	d := activeIdentity()
	delete(d, "consentEvidence")
	s, _ = operatorDB(t, nil, opRows(userConsent()))
	if err := s.validateEvidence(ctx, d, "u"); err != nil || d["consentEvidence"] == nil {
		t.Fatal(d, err)
	}
	d["consentEvidenceNonce"] = "changed"
	if err := s.validateEvidence(ctx, d, "u"); err != registry.ErrState {
		t.Fatal(err)
	}
}

func TestIdentityValidation(t *testing.T) {
	ctx := t.Context()
	n := newIdentityNetwork()
	s := OperatorRegistry{}
	check := func(d bson.M, user string, want error) {
		t.Helper()
		if err := s.validateLink(ctx, n, d, user); err != want {
			t.Fatal(d, user, err, want)
		}
	}
	check(activeIdentity(), "", registry.ErrState)
	for _, key := range []string{"schemaVersion", "registryScope", "deploymentId", "localUserId", "status", "linkId", "keyVersion", "suite", "consentVersion", "networkIdentityCommitment", "verifiedAt", "activeFromPeriod", "consentEvidenceNonce"} {
		d := activeIdentity()
		delete(d, key)
		check(d, "u", registry.ErrState)
	}
	d := activeIdentity()
	d["status"] = "PENDING"
	check(d, "u", registry.ErrState)
	d["pendingOperation"] = bson.M{"action": p.GlobalIdentityActionLink}
	check(d, "u", nil)
	d = activeIdentity()
	d["status"] = "UNLINKED"
	d["inactiveFromPeriod"] = "2025-03"
	d["purgeRequested"] = true
	check(d, "u", registry.ErrState)
	d["purgeRequestedAt"] = identityAt
	check(d, "u", registry.ErrState)
	d["purgeTombstoneId"] = "gitomb_test"
	check(d, "u", nil)
	d["purgedAt"] = "bad"
	check(d, "u", registry.ErrState)
	d["purgedAt"] = identityAt
	check(d, "u", registry.ErrState)
	d["localUserId"] = "gitomb_test"
	check(d, "gitomb_test", registry.ErrState)
	delete(d, "purgeTombstoneId")
	check(d, "gitomb_test", registry.ErrState)
	d["purgeUnlinkIdempotencyKey"] = "giunlink_test"
	check(d, "gitomb_test", nil)
	d = activeIdentity()
	d["acceptedResponse"] = storeIdentityMutationResponse(n.result)
	d["lastOperationIdempotencyKey"] = "operation"
	for _, key := range []string{"lastOperationIdempotencyKey", "linkId", "latestEventIndex", "latestEventHash", "status"} {
		bad := maps.Clone(d)
		bad[key] = "different"
		if key == "status" {
			bad[key] = "UNLINKED"
		}
		if key == "lastOperationIdempotencyKey" {
			bad[key] = ""
		}
		check(bad, "u", registry.ErrState)
	}
	check(d, "u", nil)
	delete(nested(d, "acceptedResponse"), "duplicate")
	check(d, "u", registry.ErrState)
}

func TestIdentityReceipts(t *testing.T) {
	r := identityReceipt()
	r.Link.InactiveFromPeriod = "2025-04"
	if got := readIdentityMutationResponse(storeIdentityMutationResponse(r)); !reflect.DeepEqual(r, got) {
		t.Fatal(got)
	}
	for _, v := range []p.GlobalIdentityPresenceBatchResponse{{}, {Complete: true, BatchID: "b", Event: &p.GlobalIdentityEvent{EventID: "id"}, Snapshot: &p.GlobalIdentityDedupSnapshot{Period: "2025-02", DuplicateReduction: 2}}} {
		if got := readIdentityPresenceBatchResponse(storeIdentityPresenceBatchResponse(v)); !reflect.DeepEqual(v, got) {
			t.Fatal(got)
		}
	}
}

func pendingIdentity(n *identityNetwork, action string) bson.M {
	d := activeIdentity()
	o := activeIdentity()
	o["idempotencyKey"] = "operation"
	o["action"] = action
	o["effectivePeriod"] = identityMonth
	o["reasonCommitment"] = p.Digest([]byte("reason"))
	if action == p.GlobalIdentityActionLink {
		d["status"] = "PENDING"
	}
	_, _, o["payloadHash"] = identityRequest(n, d, o)
	d["pendingOperation"] = o
	return d
}

func TestIdentityOperationValidation(t *testing.T) {
	ctx := t.Context()
	s := OperatorRegistry{}
	n := newIdentityNetwork()
	for _, key := range []string{"effectivePeriod", "payloadHash", "idempotencyKey", "verifiedAt", "keyVersion", "suite", "consentVersion", "networkIdentityCommitment", "consentEvidenceNonce", "reasonCommitment", "action", "status"} {
		action := p.GlobalIdentityActionLink
		if key == "status" || key == "reasonCommitment" || key == "action" {
			action = p.GlobalIdentityActionCorrect
		}
		d := pendingIdentity(n, action)
		o := nested(d, "pendingOperation")
		if key == "status" {
			d["status"] = "UNLINKED"
		} else {
			delete(o, key)
		}
		if key != "payloadHash" {
			_, _, o["payloadHash"] = identityRequest(n, d, o)
		}
		if err := s.completeIdentity(ctx, n, d); err != registry.ErrState {
			t.Fatal(key, err)
		}
	}
	if n.mutations != 0 {
		t.Fatal(n.mutations)
	}
	for _, tc := range []struct {
		action string
		change func(*p.GlobalIdentityMutationResponse)
	}{
		{p.GlobalIdentityActionLink, func(r *p.GlobalIdentityMutationResponse) { r.Link.Status = "UNLINKED" }},
		{p.GlobalIdentityActionLink, func(r *p.GlobalIdentityMutationResponse) { r.Event.Period = "other" }},
		{p.GlobalIdentityActionLink, func(r *p.GlobalIdentityMutationResponse) { r.Link.ActiveFromPeriod = "other" }},
		{p.GlobalIdentityActionCorrect, func(r *p.GlobalIdentityMutationResponse) { r.Link.LinkID = "other" }},
		{p.GlobalIdentityActionCorrect, func(r *p.GlobalIdentityMutationResponse) { r.Link.ActiveFromPeriod = "other" }},
		{p.GlobalIdentityActionUnlink, func(r *p.GlobalIdentityMutationResponse) { r.Link.Status = "UNLINKED" }},
		{p.GlobalIdentityActionLink, func(r *p.GlobalIdentityMutationResponse) { r.Link.InactiveFromPeriod = "other" }},
		{p.GlobalIdentityActionLink, func(r *p.GlobalIdentityMutationResponse) { r.Link.KeyVersion++ }},
		{p.GlobalIdentityActionLink, func(r *p.GlobalIdentityMutationResponse) { r.Link.Suite = "other" }},
		{p.GlobalIdentityActionLink, func(r *p.GlobalIdentityMutationResponse) { r.Link.ConsentVersion = "other" }},
		{p.GlobalIdentityActionLink, func(r *p.GlobalIdentityMutationResponse) { r.Link.VerifiedAt = "other" }},
	} {
		n := newIdentityNetwork()
		tc.change(&n.result)
		if err := s.completeIdentity(ctx, n, pendingIdentity(n, tc.action)); err != registry.ErrProtocol {
			t.Fatal(n.result, err)
		}
	}
}

func TestIdentityLinkRetryAndRotation(t *testing.T) {
	ctx := t.Context()
	n := newIdentityNetwork()
	ok, fail := testdb.Written(1), testdb.Failure()
	run := func(d, e bson.M, steps ...bson.D) error {
		s, db := operatorDB(t, n, steps...)
		err := s.linkIdentity(ctx, n, n.key, identityMonth, "u", "u@example.test", e, d)
		if len(db.Commands) != len(steps) {
			t.Fatal(len(db.Commands), err)
		}
		return err
	}
	e := userConsent()
	if err := run(bson.M{}, e); err != registry.ErrState {
		t.Fatal(err)
	}
	purging := activeIdentity()
	purging["purgeRequested"] = true
	purging["purgeTombstoneId"] = "gitomb_test"
	purging["purgeRequestedAt"] = identityAt
	if err := run(purging, e); err != registry.ErrState {
		t.Fatal(err)
	}
	if err := run(activeIdentity(), e); err != nil || n.mutations != 0 {
		t.Fatal(err)
	}
	n.evaluateErr = registry.ErrTrust
	if err := run(nil, e); err != registry.ErrTrust {
		t.Fatal(err)
	}
	n.evaluateErr = nil
	if err := run(nil, nil); err != registry.ErrState {
		t.Fatal(err)
	}
	if err := run(nil, e, fail); err == nil {
		t.Fatal("failed insert")
	}
	unlinked := activeIdentity()
	unlinked["status"] = "UNLINKED"
	if err := run(unlinked, e, fail); err == nil {
		t.Fatal("failed replacement")
	}
	n.requestErr = registry.ErrTrust
	if err := run(nil, e, ok); err != registry.ErrTrust {
		t.Fatal(err)
	}
	n.requestErr = nil
	pending := pendingIdentity(n, p.GlobalIdentityActionLink)
	if err := run(pending, e, ok); err != nil || pending["status"] != "ACTIVE" || pending["pendingOperation"] != nil {
		t.Fatal(err, pending)
	}
	n.key.Version = 2
	n.result.Link.KeyVersion = 2
	for _, d := range []bson.M{activeIdentity(), legacyIdentity()} {
		if err := run(d, e, ok, ok); err != nil || reportLong(d, "keyVersion") != 2 || d["pendingOperation"] != nil {
			t.Fatal(err, d)
		}
	}
	if err := (OperatorRegistry{}).queueIdentity(ctx, n, bson.M{}, bson.M{}, "reason"); err == nil {
		t.Fatal("missing creation time")
	}
}

func TestIdentityPurge(t *testing.T) {
	ctx := t.Context()
	fail, ok, none := testdb.Failure(), testdb.Written(1), opRows()
	for _, tc := range []struct {
		steps  []bson.D
		failed bool
	}{
		{[]bson.D{fail}, true}, {[]bson.D{none}, false}, {[]bson.D{opRows(activeIdentity()), fail}, true}, {[]bson.D{opRows(activeIdentity()), ok, none}, false}, {[]bson.D{opRows(bson.M{"purgeRequested": true}), none}, false},
	} {
		db := testdb.Offline(t, tc.steps...)
		if err := PreparePurgeUnlink(ctx, db.DB, "u", true); (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
			t.Fatal(err, len(db.Commands))
		}
		if len(tc.steps) == 3 && !db.Commands[1].Lookup("updates", "0", "u", "purgeRequested").Boolean() {
			t.Fatal(db.Commands)
		}
	}
	n := newIdentityNetwork()
	d := activeIdentity()
	d["purgeRequested"] = true
	d["purgeRequestedAt"] = identityAt
	d["purgeTombstoneId"] = "gitomb_test"
	d["status"] = "UNLINKED"
	d["lastOperationIdempotencyKey"] = "operation"
	s, db := operatorDB(t, n, opRows(d), opRows(registeredOperator()), ok)
	if err := s.preparePurgeUnlink(ctx, "u"); err != nil || n.closed != 1 || len(db.Commands) != 3 {
		t.Fatal(err, n.closed, len(db.Commands))
	}
	saved := db.Commands[2].Lookup("updates", "0", "u").Document()
	if saved.Lookup("localUserId").StringValue() != "gitomb_test" || !saved.Lookup("purgeTombstoneId").IsZero() {
		t.Fatal(saved)
	}
	s, _ = operatorDB(t, n, ok, ok, ok)
	if err := s.resumeIdentity(ctx, n, bson.M{}); err != registry.ErrState {
		t.Fatal(err)
	}
	pending := pendingIdentity(n, p.GlobalIdentityActionLink)
	n.requestErr = registry.ErrTrust
	if err := s.resumeIdentity(ctx, n, pending); err != registry.ErrTrust {
		t.Fatal(err)
	}
	n.requestErr = nil
	if err := s.resumeIdentity(ctx, n, pending); err != nil || pending["status"] != "ACTIVE" {
		t.Fatal(err)
	}
	d["status"] = "ACTIVE"
	now := time.Now().UTC().Format("2006-01")
	n.result.Link.Status = "UNLINKED"
	n.result.Event.Period = now
	n.result.Link.InactiveFromPeriod = now
	if err := s.resumeIdentity(ctx, n, d); err != nil || d["localUserId"] != "gitomb_test" || d["purgeTombstoneId"] != nil {
		t.Fatal(err, d)
	}
	if err := s.resumeIdentity(ctx, n, d); err != nil {
		t.Fatal(err)
	}
	n.result.Link.InactiveFromPeriod = identityMonth
	n.result.Event.Period = identityMonth
	s, _ = operatorDB(t, n, ok)
	if err := s.completeIdentity(ctx, n, pendingIdentity(n, p.GlobalIdentityActionUnlink)); err != nil {
		t.Fatal(err)
	}
}
