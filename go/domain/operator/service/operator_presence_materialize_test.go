package service

import (
	"context"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"maps"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/registry"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func emptyMonth(t *testing.T) bson.M {
	t.Helper()
	snapshot, err := CalculateQualifiedMAU(t.Context(), testdb.Offline(t, emptyEvidence()...).DB, identityMonth, true)
	if err != nil {
		t.Fatal(err)
	}
	src := monthReport(identityMonth)
	src["commitmentHash"] = snapshot.CommitmentHash
	src["qualifiedMauCount"] = int64(0)
	src["actionCount"] = int64(0)
	src["actionCounts"] = bson.M{}
	setMeasurementHash(src)
	acceptMonth(src)
	return src
}
func TestReuseUnchangedPresence(t *testing.T) {
	ctx := t.Context()
	src := emptyMonth(t)
	n := newIdentityNetwork()
	steps := append(emptyEvidence(), testdb.Written(1))
	steps = append(steps, emptyEvidence()...)
	s, db := operatorDB(t, n, append(steps, testdb.Written(1))...)
	first, err := s.materializePresence(ctx, n, n.key, src, "", nil)
	if err != nil || !first.ready {
		t.Fatal(first, err)
	}
	again, err := s.materializePresence(ctx, n, n.key, src, "", first)
	if err != nil || len(db.Commands) != len(steps) || reportLong(again.items[0], "version") != 0 {
		t.Fatalf("extra writes %d, version %v, error %v", len(db.Commands)-len(steps), again.items[0]["version"], err)
	}
}
func TestPresenceAttemptOverflow(t *testing.T) {
	n := newIdentityNetwork()
	s, db := operatorDB(t, n, testdb.Written(1))
	d := bson.M{"version": int64(0), "networkIdentityCommitments": []string{}, "attemptCount": int32(2147483647), "lastAttempt": bson.M{"timestamp": identityAt, "nonce": "attempt_1", "signature": "value"}}
	if err := s.deliverPresence(t.Context(), n, d); err != registry.ErrState || len(db.Commands) != 0 {
		t.Fatal(err, len(db.Commands), d["attemptCount"])
	}
}

func (n *identityNetwork) SignPresence(q *p.GlobalIdentityPresenceBatchRequest) {
	q.Timestamp = identityAt
	q.Nonce = "attempt_2"
	q.Signature = "signed"
}
func (n *identityNetwork) SubmitPresence(_ context.Context, q p.GlobalIdentityPresenceBatchRequest) (p.GlobalIdentityPresenceBatchResponse, error) {
	return p.GlobalIdentityPresenceBatchResponse{BatchID: operatorBatchID(), AcceptedAt: identityAt, Complete: true}, n.requestErr
}
func (n *identityNetwork) VerifyPresence(p.GlobalIdentityPresenceBatchRequest, []string, p.GlobalIdentityPresenceBatchResponse) error {
	return n.verifyErr
}

func TestReplaceChangedPresence(t *testing.T) {
	ctx := t.Context()
	src := emptyMonth(t)
	n := newIdentityNetwork()
	steps := append(emptyEvidence(), testdb.Written(1))
	s, db := operatorDB(t, n, append(steps, steps...)...)
	first, err := s.materializePresence(ctx, n, n.key, src, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.materializePresence(ctx, n, n.key, src, operatorBatchID(), first)
	if err != nil {
		t.Fatal(err)
	}
	if len(db.Commands) != 14 || reportLong(again.items[0], "version") != 1 || again.items[0]["supersedesBatchId"] != operatorBatchID() || first.items[0]["_id"] != again.items[0]["_id"] {
		t.Fatal(again.items, len(db.Commands))
	}
}

type missingScope struct{ *identityNetwork }

func (missingScope) Scope() string { return "" }

func TestPresenceCommitments(t *testing.T) {
	ctx := t.Context()
	none, fail := opRows(), testdb.Failure()
	n := newIdentityNetwork()
	for _, tc := range []struct {
		steps []bson.D
		fail  bool
	}{
		{[]bson.D{fail}, true}, {[]bson.D{none, fail}, true}, {[]bson.D{none, opRows(bson.M{})}, true}, {[]bson.D{none, none}, true},
		{[]bson.D{none, opRows(activeIdentity(), activeIdentity())}, false},
	} {
		s, db := operatorDB(t, n, tc.steps...)
		ids, err := s.presenceCommitments(ctx, n, n.key, identityMonth, []string{"u", "v"})
		if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) || !tc.fail && (len(ids) != 2 || ids[0] != ids[1]) {
			t.Fatal(ids, err, len(db.Commands))
		}
	}
}
func TestPresenceMaterializationFailures(t *testing.T) {
	ctx := t.Context()
	n := newIdentityNetwork()
	empty := emptyMonth(t)
	snap := QualifiedMAUSnapshot{Period: identityMonth, CommitmentHash: empty["commitmentHash"].(string)}
	if v, err := (OperatorRegistry{}).materializePresence(ctx, n, n.key, empty, "", &presenceRevision{started: true}); err != nil || !v.started {
		t.Fatal(v, err)
	}
	s, _ := operatorDB(t, n, testdb.Failure())
	if _, err := s.materializePresence(ctx, n, n.key, empty, "", nil); err == nil {
		t.Fatal("failed evidence read")
	}
	for _, tc := range []string{"digest", "chunk", "id", "insert", "links", "capacity", "count", "hash"} {
		src := maps.Clone(empty)
		snapshot := snap
		var net operatorNetwork = n
		steps := []bson.D{testdb.Written(1)}
		switch tc {
		case "digest":
			src["commitmentHash"] = ""
			steps = nil
		case "chunk":
			src["commitmentHash"] = "other"
			net = missingScope{n}
			steps = nil
		case "id":
			delete(src, "_id")
			steps = nil
		case "insert":
			steps = []bson.D{testdb.Failure()}
		case "links":
			snapshot.QualifiedUserIDs = []string{"u"}
			snapshot.QualifiedMAUCount = 1
			src["qualifiedMauCount"] = 1
			steps = []bson.D{testdb.Failure()}
		case "capacity":
			snapshot.QualifiedMAUCount = presenceSize*maxPresenceChunks + 1
			src["qualifiedMauCount"] = snapshot.QualifiedMAUCount
		case "count":
			src["qualifiedMauCount"] = 1
		case "hash":
			src["commitmentHash"] = "other"
		}
		s, db := operatorDB(t, net, steps...)
		got, err := s.storePresence(ctx, net, n.key, src, "", nil, snapshot)
		if len(db.Commands) != len(steps) {
			t.Fatal(tc, len(db.Commands), err)
		}
		if tc == "count" || tc == "hash" || tc == "capacity" {
			want := presenceMismatch
			if tc == "capacity" {
				want = presenceCapacity
			}
			if err != nil || !got.skippable || nested(got.items[0], "lastFailure")["code"] != want {
				t.Fatal(tc, got, err)
			}
		} else if err == nil {
			t.Fatal(tc, got)
		}
	}
}
func TestPresenceChunkReplacement(t *testing.T) {
	ctx := t.Context()
	n := newIdentityNetwork()
	src := emptyMonth(t)
	snap := QualifiedMAUSnapshot{Period: identityMonth, CommitmentHash: src["commitmentHash"].(string)}
	ok, fail := testdb.Written(1), testdb.Failure()
	for _, tc := range []struct {
		name  string
		steps []bson.D
		fail  bool
	}{
		{"save", []bson.D{fail}, true}, {"failure", []bson.D{ok}, false}, {"incomplete", []bson.D{ok}, false},
		{"delete", []bson.D{fail}, true}, {"conflict", []bson.D{testdb.Written(0)}, true}, {"removed", []bson.D{ok}, false},
	} {
		s, _ := operatorDB(t, n, ok)
		old, err := s.storePresence(ctx, n, n.key, src, "", nil, snap)
		if err != nil {
			t.Fatal(err)
		}
		d := old.items[0]
		stable, err := identityDigest("presence-chunk", n.Scope(), n.DeploymentID(), d["submissionId"].(string), "0")
		if err != nil || d["_id"].(bson.ObjectID).Hex() != stable[7:31] || d["idempotencyKey"] != "gipresencechunk_"+stable[7:55] {
			t.Fatal(d, err)
		}
		switch tc.name {
		case "save":
			d["payloadHash"] = "old"
		case "failure":
			d["lastFailure"] = bson.M{"code": "old"}
		case "incomplete":
			d["materializationComplete"] = false
		default:
			old.items = append(old.items, bson.M{"_id": bson.NewObjectID(), "chunkIndex": 1, "version": int64(0)})
		}
		s, db := operatorDB(t, n, tc.steps...)
		got, err := s.storePresence(ctx, n, n.key, src, "", old, snap)
		if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) || !tc.fail && len(got.items) != 1 {
			t.Fatal(tc, got, err, len(db.Commands))
		}
	}
}
