package service

import (
	"context"
	"maps"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/registry"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/util"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func (n *fakeNetwork) SignRevenue(q *p.RevenueBatchRequest) {
	q.Timestamp = util.ISO(time.Now())
	q.Signature = "signed"
}
func (n *fakeNetwork) SubmitRevenue(_ context.Context, q p.RevenueBatchRequest) (p.RevenueBatchResponse, error) {
	return p.RevenueBatchResponse{BatchID: revenueBatch(), Receipt: p.RevenueReceipt{AcceptedAt: q.Timestamp}}, n.requestErr
}
func revenueBatch() string { return "revbatch_" + strings.Repeat("b", 32) }
func revenueItem() bson.M {
	rows, stored := dailyRows(dailyAmounts{"EUR": {captured: 100, refunded: 20, count: 1}})
	hash := revenueHash("2025-01-02", 1, "", rows)
	return bson.M{"_id": bson.NewObjectID(), "version": int64(0), "schemaVersion": 1, "registryScope": "example", "deploymentId": "deploy", "period": "2025-01-02", "revision": int64(1), "kind": p.RevenueKind, "rulesetVersion": p.RevenueRulesetVersion, "commissionRateBasisPoints": int32(p.RevenueCommissionBasisPoints), "currencies": stored, "aggregateHash": hash, "payloadHash": hash, "idempotencyKey": "revenue_key", "status": "PENDING", "attemptCount": 0}
}
func TestRevenueValidation(t *testing.T) {
	n := &fakeNetwork{}
	d := revenueItem()
	q, err := revenueRequest(n, d)
	if err != nil || q.Currencies[0].NetMinor != 80 {
		t.Fatal(q, err)
	}
	for _, change := range []bson.M{
		{"currencies": nil}, {"currencies": make(bson.A, p.MaximumRevenueCurrencyRows+1)}, {"period": "bad"}, {"schemaVersion": 2}, {"registryScope": "other"}, {"deploymentId": "other"}, {"kind": "other"}, {"rulesetVersion": "old"}, {"commissionRateBasisPoints": -1}, {"idempotencyKey": "x"}, {"revision": 0}, {"supersedesBatchId": revenueBatch()}, {"revision": 2}, {"aggregateHash": "bad"}, {"payloadHash": "bad"},
	} {
		item := maps.Clone(d)
		maps.Copy(item, change)
		if _, err := revenueRequest(n, item); err != registry.ErrProtocol {
			t.Fatal(change, err)
		}
	}
	for _, change := range []bson.M{
		{"currencyCode": "?"}, {"fractionDigits": 1}, {"capturedMinor": -1}, {"capturedMinor": p.MaximumRevenueMinor + 1}, {"refundedMinor": -1}, {"refundedMinor": 101}, {"netMinor": 1}, {"commissionBasisMinor": 0}, {"estimatedCommissionMinor": -1}, {"paymentCount": -1}, {"paymentCount": p.MaximumRevenuePaymentCount + 1},
	} {
		item := revenueItem()
		maps.Copy(item["currencies"].(bson.A)[0].(bson.M), change)
		if _, err := revenueRequest(n, item); err != registry.ErrProtocol {
			t.Fatal(change, err)
		}
	}
	d["revision"] = 2
	d["supersedesBatchId"] = revenueBatch()
	d["payloadHash"] = revenueHash(q.Period, 2, revenueBatch(), q.Currencies)
	if _, err := revenueRequest(n, d); err != nil {
		t.Fatal(err)
	}
	d["currencies"] = append(d["currencies"].(bson.A), d["currencies"].(bson.A)[0])
	if _, err := revenueRequest(n, d); err != registry.ErrProtocol {
		t.Fatal(err)
	}
}

func TestRequeueRevenue(t *testing.T) {
	d := revenueItem()
	d["status"] = "BLOCKED"
	s, db := operatorDB(t, &fakeNetwork{}, opRows(registeredOperator()), opRows(d), testdb.Written(1))
	got, code := s.Requeue(t.Context(), RevenueReports, d["_id"].(bson.ObjectID).Hex())
	if code != 200 || got["status"] != "PENDING" || db.Commands[2].Lookup("update").StringValue() != revenueCollection {
		t.Fatal(got, code)
	}
}

func TestDeliverRevenue(t *testing.T) {
	ok, fail := testdb.Written(1), testdb.Failure()
	for _, tc := range []struct {
		name                string
		steps               []bson.D
		sendErr             error
		state               string
		submitted, accepted int
	}{
		{"invalid", []bson.D{ok}, nil, "BLOCKED", 0, 0}, {"attempt limit", []bson.D{ok}, nil, "BLOCKED", 0, 0},
		{"first write", []bson.D{fail, ok}, nil, "PENDING", 0, 0}, {"busy", []bson.D{ok, ok}, &registry.HTTPError{Status: 503}, "PENDING", 1, 0},
		{"receipt", []bson.D{ok, ok}, registry.ErrTrust, "BLOCKED", 1, 0}, {"last write", []bson.D{ok, fail, ok}, nil, "PENDING", 1, 0},
		{"delivered", []bson.D{ok, ok}, nil, "ACCEPTED", 1, 1},
	} {
		n := &fakeNetwork{requestErr: tc.sendErr}
		s, db := operatorDB(t, n, tc.steps...)
		s.Labels = operatorLabels(t)
		d := revenueItem()
		if tc.name == "invalid" {
			delete(d, "kind")
		}
		if tc.name == "attempt limit" {
			d["attemptCount"] = int32(math.MaxInt32)
		}
		var totals syncTotals
		if err := s.deliverRevenue(t.Context(), n, d, &totals); err != nil || len(db.Commands) != len(tc.steps) || d["status"] != tc.state || totals.submitted != tc.submitted || totals.accepted != tc.accepted || (d["acceptedResponse"] != nil) != (tc.accepted == 1) {
			t.Fatal(tc.name, d, err, totals)
		}
	}
}

type invalidDeployment struct{ *fakeNetwork }

func (invalidDeployment) DeploymentID() string { return "" }
func paymentRow(at, code string, amount float64) bson.M {
	return bson.M{"createdDate": at, "status": "approved", "currency": code, "amount": amount}
}

func TestMaterializeRevenue(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2025, 1, 3, 1, 0, 0, 0, time.UTC)
	none, fail, ok := opRows(), testdb.Failure(), testdb.Written(1)
	n := &fakeNetwork{}
	old := revenueItem()
	old["status"] = "ACCEPTED"
	old["acceptedResponse"] = bson.M{"batchId": revenueBatch()}
	invalid := maps.Clone(old)
	delete(invalid, "acceptedResponse")
	badRevision := maps.Clone(old)
	badRevision["revision"] = 0
	same := maps.Clone(old)
	same["aggregateHash"] = revenueHash("2025-01-02", 1, "", nil)
	var many []bson.M
	for _, code := range strings.Fields("AED AFN ALL AMD ANG AOA ARS AUD AWG AZN BAM BBD BDT BGN BHD BIF BMD BND BOB BOV BRL BSD BTN BWP BYN BZD CAD CDF CHE CHF CHW CLF CLP") {
		many = append(many, paymentRow("2025-01-02T00:00:00Z", code, 1))
	}
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		count  int
		failed bool
	}{
		{"read", []bson.D{fail}, 0, true}, {"decode", []bson.D{opRows(old)}, 0, true},
		{"cursor", []bson.D{badOperatorCursor(), fail, ok}, 0, true},
		{"history", []bson.D{none, fail}, 0, true}, {"too many", []bson.D{none, opRows(many...)}, 0, true},
		{"batch", []bson.D{opRows(invalid), none}, 0, true}, {"revision", []bson.D{opRows(badRevision), none}, 0, true},
		{"canonical", []bson.D{none, none}, 0, true}, {"write", []bson.D{none, none, fail}, 0, true},
		{"unchanged", []bson.D{opRows(same), none}, 0, false},
		{"duplicate", []bson.D{none, none, testdb.DuplicateKey()}, 0, false},
		{"updated", []bson.D{opRows(old), none, ok}, 1, false},
		{"prior", []bson.D{opRows(bson.M{}, bson.M{"period": "2025-01-01", "status": "PENDING"}), none, ok}, 1, false},
		{"new", []bson.D{none, opRows(paymentRow("2025-01-01T00:00:00Z", "EUR", 1), paymentRow("2025-01-02T00:00:00Z", "EUR", 2), paymentRow("0000-01-01T00:00:00+01:00", "EUR", 3)), ok, ok}, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := operatorDB(t, n, tc.steps...)
			if tc.name == "decode" {
				rejectOperatorDocument(&s, 0)
			}
			var client operatorNetwork = n
			if tc.name == "canonical" {
				client = invalidDeployment{n}
			}
			got, err := s.materializeRevenue(ctx, client, now)
			if (err != nil) != tc.failed || got != tc.count || len(db.Commands) != len(tc.steps) {
				t.Fatal(got, err, len(db.Commands))
			}
			if tc.name == "updated" {
				doc := db.Commands[2].Lookup("documents", "0").Document()
				if doc.Lookup("revision").AsInt64() != 2 || doc.Lookup("supersedesBatchId").StringValue() != revenueBatch() {
					t.Fatal(doc)
				}
			}
		})
	}
	steps := []bson.D{none, opRows(paymentRow("2024-10-01T00:00:00Z", "EUR", 1))}
	for range 32 {
		steps = append(steps, ok)
	}
	s, db := operatorDB(t, n, steps...)
	if got, err := s.materializeRevenue(ctx, n, now); err != nil || got != 32 || db.Commands[33].Lookup("documents", "0", "period").StringValue() != "2025-01-02" {
		t.Fatal(got, err)
	}
}

func TestRevenueSync(t *testing.T) {
	ctx := t.Context()
	s := OperatorRegistry{Labels: operatorLabels(t)}
	reportingRevenue.Store(true)
	busy := s.SynchronizeRevenue(ctx, false)
	reportingRevenue.Store(false)
	if busy["state"] != "BUSY" {
		t.Fatal(busy)
	}
	row, none, fail, ok := opRows(registeredOperator()), opRows(), testdb.Failure(), testdb.Written(1)
	zero, one := reportCount(0), reportCount(1)
	for _, tc := range []struct {
		steps []bson.D
		want  string
	}{
		{[]bson.D{none}, "DORMANT"},
		{[]bson.D{row, fail}, "ERROR"}, {[]bson.D{row, none, none, ok, fail}, "ERROR"}, {[]bson.D{row, none, none, ok, none, fail}, "ERROR"},
		{[]bson.D{row, none, none, ok, none, zero, one}, "BLOCKED"},
		{[]bson.D{row, none, none, ok, none, one, zero}, "PENDING"},
		{[]bson.D{row, none, none, ok, opRows(revenueItem()), ok, ok, none, none, testdb.DuplicateKey(), none, zero, zero}, "SYNCHRONIZED"},
	} {
		s, db := operatorDB(t, &fakeNetwork{}, tc.steps...)
		s.Labels = operatorLabels(t)
		got := s.SynchronizeRevenue(ctx, false)
		if got["state"] != tc.want || len(db.Commands) != len(tc.steps) || tc.want == "SYNCHRONIZED" && (got["code"] != nil || got["accepted"] != 1) {
			t.Fatal(tc.want, got, len(db.Commands))
		}
	}
}
