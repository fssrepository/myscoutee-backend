package service

import (
	"errors"
	"testing"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func failAssetDocument(any) (bson.M, error) { return nil, errors.New("invalid document") }

func TestAssetDocument(t *testing.T) {
	work := AssetLifecycleWork{}
	for _, q := range []*dto.AssetWrite{nil, {}, {ID: "a", Type: "bad"}} {
		if got, err := work.assetDocument(t.Context(), nil, "o", nil, nil, q, true); err != nil || got != nil {
			t.Fatal(got, err)
		}
	}
	q := &dto.AssetWrite{ID: "a", Type: "Supplies", CapacityTotal: 4, Description: " preview ", Details: " full ", Visibility: "Friends only"}
	if got, err := work.assetDocument(t.Context(), nil, "", nil, nil, q, true); err != nil || got != nil {
		t.Fatal(got, err)
	}
	patch, err := work.assetDocument(t.Context(), nil, "o", nil, nil, q, false)
	if err != nil || patch["quantity"] != int32(4) || patch["details"] != "preview" || patch["createdUser"] != "o" || patch["syncKey"] != "asset:a" {
		t.Fatal(patch, err)
	}
	q.Type = "Transport"
	q.Visibility = "Invitation only"
	got, err := work.assetDocument(t.Context(), nil, "o", nil, patch, q, false)
	if err != nil || got["details"] != "preview" || got["quantity"] != int32(1) || got["visibility"] != "Invitation only" {
		t.Fatal(got, err)
	}
	q.Policies = []*shared.PolicyItem{nil, {}, {Description: new(" description ")}, {Title: new("title"), Required: new(false)}, {ID: new("id"), Required: new(true)}}
	q.Visibility = ""
	q.Quantity = new(int32(-1))
	if got, err := work.assetDocument(t.Context(), nil, "o", nil, patch, q, true); err != nil || got["pricing"] != nil {
		t.Fatal(got, err)
	}
	q.Pricing = &shared.PricingConfig{Enabled: new(true)}
	got, err = work.assetDocument(t.Context(), nil, "o", nil, patch, q, true)
	if err != nil || got["details"] != "full" || got["quantity"] != int32(0) || got["pricing"].(bson.M)["enabled"] != true || got["visibility"] != "Public" {
		t.Fatal(got, err)
	}
	policies := got["policies"].(bson.A)
	if len(policies) != 3 || policies[0].(bson.M)["_id"] == "" || policies[1].(bson.M)["required"] != false || policies[2].(bson.M)["_id"] != "id" {
		t.Fatal(policies)
	}
	work.encodeDocument = failAssetDocument
	if _, err := work.assetDocument(t.Context(), nil, "o", nil, nil, q, true); err == nil {
		t.Fatal("expected pricing error")
	}
	q.Requests = []*shared.AssetMemberRequest{{ID: new("r"), Booking: &shared.AssetRequestBooking{}}}
	if _, err := work.assetDocument(t.Context(), nil, "o", nil, nil, q, true); err == nil {
		t.Fatal("expected booking error")
	}
}

func TestNormalizedAssetRequests(t *testing.T) {
	w := AssetLifecycleWork{}
	for _, b := range []*shared.AssetRequestBooking{nil, {}} {
		if got, err := w.bookingDocument(b); got != nil || err != nil {
			t.Fatal(got, err)
		}
	}
	consent := &shared.AssetRequestBooking{AcceptedPolicyIDs: []string{"x"}}
	if got, err := w.bookingDocument(consent); got == nil || err != nil {
		t.Fatal(got, err)
	}
	rows := []*shared.AssetMemberRequest{nil, {}, {ID: new("gone"), Status: "D"}, {ID: new("a"), UserID: new("u"), Status: "accepted", Gender: "woman", Booking: &shared.AssetRequestBooking{EventID: new(" e ")}}, {ID: new("b"), Status: "new"}}
	got, err := w.normalizedRequests(rows)
	if err != nil || len(got) != 3 || got[0].(bson.M)["status"] != "deleted" || got[1].(bson.M)["booking"].(bson.M)["eventId"] != "e" || got[2].(bson.M)["status"] != "pending" {
		t.Fatal(got, err)
	}
	n := 0
	w.encodeDocument = func(v any) (bson.M, error) {
		n++
		if n == 2 {
			return failAssetDocument(v)
		}
		return shared.Document(v)
	}
	if _, err := w.bookingDocument(consent); err == nil {
		t.Fatal("expected normalized booking error")
	}
}

func TestPersistAsset(t *testing.T) {
	current := bson.M{"_id": "a", "version": int64(5)}
	for _, tc := range []struct {
		before bson.M
		reply  bson.D
		status int
	}{{nil, testdb.Failure(), 503}, {nil, testdb.DuplicateKey(), 409}, {nil, testdb.Written(1), 200}, {current, testdb.Failure(), 503}, {current, testdb.Written(0), 409}, {current, testdb.Written(1), 200}} {
		got, status := persistAsset(t.Context(), testdb.Offline(t, tc.reply).DB, tc.before, bson.M{"title": "Test"})
		if status != tc.status || status == 200 && (got["_id"] == nil || got["title"] != "Test" || tc.before != nil && got["version"] != int64(6)) {
			t.Fatal(got, status)
		}
	}
}
