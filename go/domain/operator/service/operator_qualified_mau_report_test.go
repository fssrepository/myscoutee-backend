package service

import (
	"context"
	"errors"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/registry"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/util"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func (n *fakeNetwork) SignMAU(q *p.BatchRequest) {
	q.Timestamp = util.ISO(time.Now())
	q.Nonce = "nonce"
	q.Signature = "signed"
}
func (n *fakeNetwork) SubmitMAU(_ context.Context, q p.BatchRequest) (p.BatchResponse, error) {
	return p.BatchResponse{BatchID: operatorBatchID(), Receipt: p.MAUReceipt{AcceptedAt: q.Timestamp, QualifiedMAUCount: q.QualifiedMAUCount}}, n.requestErr
}
func (n *fakeNetwork) VerifyMAU(p.BatchRequest, p.BatchResponse) error { return n.verifyErr }
func operatorBatchID() string                                          { return "batch_" + strings.Repeat("a", 32) }
func monthReport(month string) bson.M {
	hash := p.Digest([]byte(month))
	item := bson.M{"_id": bson.NewObjectID(), "schemaVersion": 1, "version": int64(0), "registryScope": "example", "deploymentId": "deploy", "period": month, "windowStart": "2025-01-30T00:00:00Z", "windowEnd": "2025-03-01T00:00:00Z", "revision": int64(1), "kind": p.QualifiedMAUKind, "rulesetVersion": p.QualifiedMAURuleset, "qualifiedMauCount": int64(1), "actionCount": int64(2), "actionCounts": bson.M{"rate": 2}, "commitmentHash": hash, "idempotencyKey": "qmau_test", "status": "PENDING"}
	setMeasurementHash(item)
	return item
}
func setMeasurementHash(d bson.M) {
	d["payloadHash"] = measurementPayload(p.BatchRequest{Period: d["period"].(string), RulesetVersion: p.QualifiedMAURuleset, QualifiedMAUCount: reportLong(d, "qualifiedMauCount"), CommitmentHash: d["commitmentHash"].(string), Revision: reportLong(d, "revision")})
}
func acceptMonth(d bson.M) {
	d["status"] = "ACCEPTED"
	d["acceptedResponse"] = storedBatchResponse(p.BatchResponse{BatchID: operatorBatchID(), Receipt: p.MAUReceipt{QualifiedMAUCount: reportLong(d, "qualifiedMauCount")}})
}
func badOperatorCursor() bson.D {
	return bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(8), "ns": "test.data", "firstBatch": bson.A{}}}}
}
func rejectOperatorDocument(s *OperatorRegistry, skip int) {
	reg := bson.NewRegistry()
	reg.RegisterTypeDecoder(reflect.TypeFor[bson.M](), bson.ValueDecoderFunc(func(dc bson.DecodeContext, r bson.ValueReader, v reflect.Value) error {
		if skip == 0 {
			return errors.New("invalid report")
		}
		skip--
		normal := bson.NewRegistry()
		decoder, err := normal.LookupDecoder(v.Type())
		if err != nil {
			return err
		}
		dc.Registry = normal
		return decoder.DecodeValue(dc, r, v)
	}))
	s.DB = s.DB.Client().Database("test", options.Database().SetRegistry(reg))
}

func TestMeasurementRequest(t *testing.T) {
	n := &fakeNetwork{}
	d := monthReport("2025-02")
	if q, err := measurementRequest(n, d); err != nil || q.QualifiedMAUCount != 1 {
		t.Fatal(q, err)
	}
	for _, change := range []bson.M{
		{"status": "UNKNOWN"}, {"schemaVersion": 2}, {"registryScope": "other"}, {"deploymentId": "other"}, {"idempotencyKey": ""}, {"revision": 0}, {"revision": 2}, {"supersedesBatchId": operatorBatchID()},
		{"kind": "unknown"}, {"rulesetVersion": "old"}, {"qualifiedMauCount": -1}, {"actionCounts": nil}, {"period": "bad"}, {"windowStart": "bad"}, {"windowEnd": "bad"}, {"commitmentHash": "bad"}, {"payloadHash": "bad"},
		{"actionCounts": bson.M{"other": 1}}, {"actionCounts": bson.M{"rate": 0}}, {"actionCounts": bson.M{"rate": int64(math.MaxInt64), "host": 1}}, {"actionCount": 1},
		{"status": "ACCEPTED"}, {"status": "ACCEPTED", "acceptedResponse": bson.M{"duplicate": false}}, {"status": "ACCEPTED", "acceptedResponse": bson.M{"duplicate": true, "receipt": bson.M{}}},
	} {
		item := maps.Clone(d)
		maps.Copy(item, change)
		if _, err := measurementRequest(n, item); !errors.Is(err, registry.ErrProtocol) {
			t.Fatal(change, err)
		}
	}
	if !validReport(n, bson.M{"status": "BLOCKED", "revision": 2, "supersedesBatchId": operatorBatchID(), "schemaVersion": int32(1), "registryScope": "example", "deploymentId": "deploy", "idempotencyKey": "key"}) {
		t.Fatal("valid revision rejected")
	}
	acceptMonth(d)
	n.verifyErr = registry.ErrTrust
	if _, err := measurementRequest(n, d); err != registry.ErrTrust {
		t.Fatal(err)
	}
	b := p.BatchResponse{Duplicate: true, BatchID: "b", Receipt: p.MAUReceipt{LedgerIndex: 1, QualifiedMAUCount: 3, Signature: "signature"}}
	if got, err := readBatchResponse(storedBatchResponse(b)); err != nil || !reflect.DeepEqual(got, b) {
		t.Fatal(got, err)
	}
}

func reportMonths(now time.Time) []bson.M {
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	var rows []bson.M
	for i := 6; i > 0; i-- {
		rows = append(rows, monthReport(first.AddDate(0, -i, 0).Format("2006-01")))
	}
	return rows
}
func emptyEvidence() []bson.D { return slices.Repeat([]bson.D{opRows()}, 6) }
func TestMaterializeMonthlyReports(t *testing.T) {
	now := time.Date(2025, 8, 7, 0, 0, 0, 0, time.UTC)
	ctx := t.Context()
	rows := reportMonths(now)
	evidence := evidenceRows(mauAction("a", "s", "2025-02-01T00:00:00Z"), mauAction("a", "t", "2025-02-15T00:00:00Z"))
	snap, err := CalculateQualifiedMAU(ctx, testdb.Offline(t, evidence...).DB, "2025-02", false)
	if err != nil {
		t.Fatal(err)
	}
	first := rows[0]
	first["commitmentHash"] = snap.CommitmentHash
	acceptMonth(first)
	for _, key := range []string{"", "qualifiedMauCount", "actionCount", "commitmentHash", "windowStart", "windowEnd"} {
		old := maps.Clone(first)
		switch key {
		case "qualifiedMauCount":
			old[key] = 2
		case "actionCount":
			old[key] = 3
			old["actionCounts"] = bson.M{"rate": 3}
		case "commitmentHash":
			old[key] = p.Digest([]byte("other"))
		case "windowStart", "windowEnd":
			old[key] = "2025-01-01T00:00:00Z"
		}
		setMeasurementHash(old)
		steps := append([]bson.D{opRows(append([]bson.M{old}, rows[1:]...)...)}, evidence...)
		want := 0
		if key != "" {
			want = 1
			steps = append(steps, testdb.Written(1))
		}
		n := &fakeNetwork{}
		s, db := operatorDB(t, n, steps...)
		if count, err := s.materializeMeasurements(ctx, n, now); err != nil || count != want || len(db.Commands) != len(steps) {
			t.Fatal(key, count, err, len(db.Commands))
		}
		if want != 0 {
			item := db.Commands[len(db.Commands)-1].Lookup("documents", "0").Document()
			if item.Lookup("supersedesBatchId").StringValue() != operatorBatchID() || item.Lookup("revision").AsInt64() != 2 || item.Lookup("actionCounts", "rate").AsInt64() != 2 {
				t.Fatal(item)
			}
		}
	}
}
func TestMonthlyReportFailures(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2025, 8, 7, 0, 0, 0, 0, time.UTC)
	n := &fakeNetwork{}
	rows := reportMonths(now)
	fail := testdb.Failure()
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		want   int
		failed bool
	}{
		{"find", []bson.D{fail}, 0, true}, {"decode", []bson.D{opRows(bson.M{})}, 0, true}, {"invalid", []bson.D{opRows(bson.M{})}, 0, true}, {"cursor", []bson.D{badOperatorCursor(), fail, testdb.Written(1)}, 0, true},
		{"calculation", []bson.D{opRows(), fail}, 0, true},
		{"insert", append(append([]bson.D{opRows()}, emptyEvidence()...), fail), 0, true},
		{"duplicate", append(append([]bson.D{opRows(rows[1:]...)}, emptyEvidence()...), testdb.DuplicateKey()), 0, false},
		{"new", append(append([]bson.D{opRows(rows[1:]...)}, emptyEvidence()...), testdb.Written(1)), 1, false},
	} {
		s, db := operatorDB(t, n, tc.steps...)
		if tc.name == "decode" {
			rejectOperatorDocument(&s, 0)
		}
		if count, err := s.materializeMeasurements(ctx, n, now); (err != nil) != tc.failed || count != tc.want || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.name, count, err, len(db.Commands))
		}
	}
	acceptMonth(rows[0])
	nested(rows[0], "acceptedResponse")["batchId"] = "bad"
	s, _ := operatorDB(t, n, append([]bson.D{opRows(rows...)}, emptyEvidence()...)...)
	if _, err := s.materializeMeasurements(ctx, n, now); err != registry.ErrProtocol {
		t.Fatal(err)
	}
}

func TestDeliverMonth(t *testing.T) {
	ctx := t.Context()
	ok := testdb.Written(1)
	for _, tc := range []struct {
		name    string
		steps   []bson.D
		sendErr error
		failed  bool
	}{
		{"invalid", nil, nil, true}, {"update", []bson.D{testdb.Failure()}, nil, true}, {"submit", []bson.D{ok}, registry.ErrTrust, true}, {"done", []bson.D{ok, ok}, nil, false},
	} {
		n := &fakeNetwork{requestErr: tc.sendErr}
		s, db := operatorDB(t, n, tc.steps...)
		item := monthReport("2025-02")
		if tc.name == "invalid" {
			delete(item, "kind")
		}
		if err := s.deliverMeasurement(ctx, n, item); (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.name, err, len(db.Commands))
		}
		if !tc.failed && (item["status"] != "ACCEPTED" || item["version"] != int64(2) || nested(item, "lastAttempt")["nonce"] != "nonce") {
			t.Fatal(item)
		}
	}
}

func TestMeasurementAttemptOverflow(t *testing.T) {
	item := monthReport("2025-02")
	item["attemptCount"] = int32(math.MaxInt32)
	n := &fakeNetwork{}
	s, db := operatorDB(t, n, testdb.Written(1), testdb.Written(1))
	if err := s.deliverMeasurement(t.Context(), n, item); err != registry.ErrProtocol || len(db.Commands) != 0 {
		t.Fatalf("attempt count %v, writes %d, error %v", item["attemptCount"], len(db.Commands), err)
	}
}
