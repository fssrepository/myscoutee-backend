package service

import (
	"strconv"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/registry"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSendPresence(t *testing.T) {
	ctx := t.Context()
	ok, fail := testdb.Written(1), testdb.Failure()
	for _, tc := range []struct {
		name  string
		steps []bson.D
		fail  bool
	}{
		{"invalid", nil, true}, {"history", nil, true}, {"limit", nil, true}, {"save", []bson.D{fail}, true}, {"send", []bson.D{ok}, true}, {"verify", []bson.D{ok}, true}, {"complete", []bson.D{ok, ok}, false},
	} {
		n := newIdentityNetwork()
		d := presenceChunk(monthReport(identityMonth), nil)
		switch tc.name {
		case "invalid":
			delete(d, "networkIdentityCommitments")
		case "history":
			delete(d, "attemptCount")
		case "limit":
			markAttempt(d)
			hashes := make([]string, maxPresenceAttempts)
			q, _ := presenceRequest(d)
			hashes[0] = presenceRequestHash(q, identityAt, "attempt_1")
			for i := 1; i < len(hashes); i++ {
				hashes[i] = p.Digest([]byte(strconv.Itoa(i)))
			}
			d["signedRequestHashes"] = hashes
			d["attemptCount"] = maxPresenceAttempts
		case "send":
			n.requestErr = registry.ErrState
		case "verify":
			n.verifyErr = registry.ErrTrust
		}
		s, db := operatorDB(t, n, tc.steps...)
		if err := s.deliverPresence(ctx, n, d); (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) || !tc.fail && (d["status"] != "ACCEPTED" || d["version"] != int64(2)) {
			t.Fatal(tc.name, err, len(db.Commands))
		}
	}
}
func TestPresenceDeliveryFailure(t *testing.T) {
	ctx := t.Context()
	n := newIdentityNetwork()
	d := presenceChunk(monthReport(identityMonth), nil)
	for _, other := range []bson.M{{"status": "ACCEPTED"}, {"status": "PENDING", "version": 2}} {
		s, db := operatorDB(t, n, opRows(other))
		if err := s.presenceFailure(ctx, n, d, registry.ErrState); err != nil || len(db.Commands) != 1 {
			t.Fatal(err)
		}
	}
	for err, retry := range map[error]bool{registry.ErrState: false, registry.ErrProtocol: false, registry.ErrTrust: true, &registry.HTTPError{Status: 400}: false, &registry.HTTPError{Code: "busy", Status: 429}: true} {
		s, db := operatorDB(t, n, opRows(d), testdb.Written(1))
		if e := s.presenceFailure(ctx, n, d, err); e != nil {
			t.Fatal(e)
		}
		saved := db.Commands[1].Lookup("updates", "0", "u").Document()
		if saved.Lookup("lastFailure", "retryable").Boolean() != retry || saved.Lookup("nextRetryAt").IsZero() == retry {
			t.Fatal(saved)
		}
	}
}

func TestPresenceSyncCursor(t *testing.T) {
	ctx := t.Context()
	n := newIdentityNetwork()
	none, fail := opRows(), testdb.Failure()
	month := func(period string, revision int) bson.M {
		src := monthReport(period)
		src["revision"] = revision
		if revision > 1 {
			src["supersedesBatchId"] = operatorBatchID()
		}
		src["payloadHash"] = measurementPayload(p.BatchRequest{Period: period, RulesetVersion: p.QualifiedMAURuleset, QualifiedMAUCount: 1, CommitmentHash: src["commitmentHash"].(string), Revision: int64(revision), SupersedesBatchID: optionalBatch(src)})
		acceptMonth(src)
		return src
	}
	a, b, c := month("2025-01", 1), month("2025-01", 2), month("2025-02", 1)
	final := func(d bson.M) bson.M { item := presenceChunk(d, nil); acceptedPresence(item, true); return item }
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		failed bool
	}{
		{"find", []bson.D{fail}, true}, {"report", []bson.D{opRows(bson.M{})}, true}, {"chunks", []bson.D{none, fail}, true},
		{"advance", []bson.D{none, badOperatorCursor(), fail, testdb.Written(1)}, true},
		{"tail", []bson.D{none, opRows(final(a))}, true}, {"orphan", []bson.D{opRows(c), opRows(final(a))}, true},
		{"decode next", []bson.D{opRows(a), opRows(final(a), final(a))}, true},
		{"invalid revision", []bson.D{opRows(a), opRows(final(b))}, true},
		{"revisions", []bson.D{opRows(a, b, c), opRows(final(a), final(b), final(c))}, false},
		{"empty", []bson.D{opRows(a), opRows(final(a))}, false},
	} {
		s, db := operatorDB(t, n, tc.steps...)
		if tc.name == "decode next" {
			rejectOperatorDocument(&s, 2)
		}
		if err := s.synchronizePresence(ctx, n, false); (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.name, err, len(db.Commands))
		}
	}
}
func optionalBatch(d bson.M) string { b, _ := d["supersedesBatchId"].(string); return b }

func TestPresencePeriodDelivery(t *testing.T) {
	ctx := t.Context()
	ok, fail := testdb.Written(1), testdb.Failure()
	src := monthReport(identityMonth)
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		failed bool
	}{
		{"invalid", nil, true}, {"budget", nil, false}, {"accepted", nil, false}, {"blocked", nil, false}, {"deferred", nil, false},
		{"forced", []bson.D{ok, ok}, false}, {"due", []bson.D{ok, ok}, false}, {"failure", []bson.D{fail, fail}, true},
		{"recorded", []bson.D{fail, opRows(bson.M{"version": 1, "status": "PENDING"})}, false},
		{"changed key", []bson.D{fail}, true}, {"incomplete", []bson.D{fail}, true},
	} {
		n := newIdentityNetwork()
		d := presenceChunk(src, nil)
		budget := 1
		switch tc.name {
		case "invalid":
			delete(d, "suite")
		case "budget":
			budget = 0
		case "accepted":
			acceptedPresence(d, false)
		case "blocked":
			d["status"] = "BLOCKED"
		case "deferred", "forced":
			d["nextRetryAt"] = "2099-01-01T00:00:00Z"
		case "due":
			d["nextRetryAt"] = "2001-01-01T00:00:00Z"
		case "changed key":
			n.key.Version = 2
		case "incomplete":
			blockPresence(d, presenceMismatch, identityAt)
		}
		s, db := operatorDB(t, n, tc.steps...)
		err := s.presencePeriod(ctx, n, n.key, []bson.M{src}, map[int64][]bson.M{1: {d}}, tc.name == "forced", &budget)
		if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) || (tc.name == "forced" || tc.name == "due") && budget != 0 {
			t.Fatal(tc.name, err, len(db.Commands), budget)
		}
	}
}

func TestPresencePeriodRevisions(t *testing.T) {
	ctx := t.Context()
	ok, fail := testdb.Written(1), testdb.Failure()
	n := newIdentityNetwork()
	a, b, c := monthReport(identityMonth), monthReport(identityMonth), monthReport(identityMonth)
	b["revision"] = 2
	c["revision"] = 3
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		failed bool
	}{
		{"new", append(emptyEvidence(), ok), false}, {"prior", append(emptyEvidence(), ok), false},
		{"blocked", nil, false}, {"already final", nil, false}, {"supersede failed", append(append(emptyEvidence(), ok), fail), true},
		{"supersede", append(append(append(emptyEvidence(), ok, ok), emptyEvidence()...), ok), false},
	} {
		sources := []bson.M{a, b}
		groups := map[int64][]bson.M{}
		first := presenceChunk(a, nil)
		switch tc.name {
		case "new":
			sources = sources[:1]
		case "prior":
			acceptedPresence(first, true)
			groups[1] = []bson.M{first}
		case "blocked":
			first["status"] = "BLOCKED"
			groups[1] = []bson.M{first}
		case "already final":
			acceptedPresence(first, true)
			groups[1] = []bson.M{first}
			second := presenceChunk(b, nil)
			second["status"] = "BLOCKED"
			groups[2] = []bson.M{second}
			sources = append(sources, c)
		}
		budget := 1
		s, db := operatorDB(t, n, tc.steps...)
		err := s.presencePeriod(ctx, n, n.key, sources, groups, false, &budget)
		if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.name, err, len(db.Commands))
		}
	}
}
