package repository

import (
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestRecordContributionRecomputesDeltaAfterRevisionConflict(t *testing.T) {
	db := testdb.Offline(t, testdb.Written(1),
		testdb.Rows("affiliatePartners", bson.M{"revision": int32(1)}),
		testdb.Rows("affiliatePaymentContributions"), testdb.Written(0),
		testdb.Rows("affiliatePartners", bson.M{"revision": int64(2)}),
		testdb.Rows("affiliatePaymentContributions", bson.M{
			"version": int32(1), "currency": "EUR", "gross": float64(100),
			"refunded": int64(20), "bookings": int32(2), "purchases": int32(1),
		}),
		testdb.Written(1), testdb.Written(1), testdb.Written(1))
	if err := RecordContribution(t.Context(), db.DB, "owner", "payment", 2, "EUR", 150, 30, 1); err != nil {
		t.Fatal(err)
	}
	if len(db.Commands) != 9 {
		t.Fatal(db.Commands)
	}
	claim := db.Commands[6].Lookup("updates", "0").Document()
	op := claim.Lookup("u", "$set", "pending").Document()
	id := op.Lookup("id").StringValue()
	if id == "" || claim.Lookup("q", "revision").Int64() != 2 || claim.Lookup("q", "pending").Type != bson.TypeNull {
		t.Fatalf("claim %v", claim)
	}
	write := db.Commands[7].Lookup("updates", "0").Document()
	next := write.Lookup("u", "0", "$replaceWith", "$cond", "1", "$literal").Document()
	if write.Lookup("q", "_id").StringValue() != "owner:payment" || !write.Lookup("upsert").Boolean() ||
		next.Lookup("version").Int64() != 2 || next.Lookup("gross").Int64() != 150 || next.Lookup("purchases").Int64() != 1 {
		t.Fatalf("contribution %v", write)
	}
	final := db.Commands[8].Lookup("updates", "0").Document()
	if final.Lookup("q", "pending.id").StringValue() != id || final.Lookup("q", "_id").StringValue() != "owner" ||
		final.Lookup("u", "$unset", "pending").StringValue() != "" {
		t.Fatalf("completion %v", final)
	}
	for field, want := range map[string]int64{
		"totals.EUR.grossMinor": 50, "totals.EUR.refundedMinor": 10, "totals.EUR.netMinor": 40,
		"eventBookings": -1, "purchases": 0, "revision": 1,
	} {
		if got := final.Lookup("u", "$inc", field).Int64(); got != want {
			t.Errorf("%s increment %d, want %d", field, got, want)
		}
	}
}

func TestRecordContributionRecoversPendingOnReplay(t *testing.T) {
	partner := testdb.Rows("affiliatePartners", bson.M{})
	pending := testdb.Rows("affiliatePartners", bson.M{"pending": bson.M{"id": "prior", "next": bson.M{"_id": "owner:payment", "version": int64(2)}, "delta": bson.M{"purchases": int64(1)}}})
	current := testdb.Rows("affiliatePaymentContributions", bson.M{"version": int64(2)})
	for _, tc := range []struct {
		name  string
		reads []bson.D
	}{
		{"pending at first read", []bson.D{pending}},
		{"pending at recheck", []bson.D{partner, current, pending}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replies := append([]bson.D{testdb.Written(1)}, tc.reads...)
			db := testdb.Offline(t, append(replies, testdb.Written(1), testdb.Written(1), partner, current, partner)...)
			if err := RecordContribution(t.Context(), db.DB, "owner", "payment", 2, "EUR", 0, 0, 0); err != nil {
				t.Fatal(err)
			}
			if len(db.Commands) != len(replies)+5 || db.Commands[len(replies)+1].Lookup("updates", "0", "q", "pending.id").StringValue() != "prior" {
				t.Fatal(db.Commands)
			}
		})
	}
}

func TestRecordContributionFailures(t *testing.T) {
	ok, fail := testdb.Written(1), testdb.Failure()
	partner := testdb.Rows("affiliatePartners", bson.M{})
	missing := testdb.Rows("affiliatePaymentContributions")
	current := testdb.Rows("affiliatePaymentContributions", bson.M{"version": int32(2)})
	changed := testdb.Rows("affiliatePaymentContributions", bson.M{"version": int32(1), "currency": "USD"})
	invalid := testdb.Rows("affiliatePartners", bson.M{"pending": bson.M{}})
	busy := []bson.D{ok}
	for range 20 {
		busy = append(busy, partner, missing, testdb.Written(0))
	}
	for _, tc := range []struct {
		name    string
		replies []bson.D
		want    string
	}{
		{"initialize", []bson.D{fail}, "write denied"},
		{"partner", []bson.D{ok, fail}, "write denied"},
		{"incomplete pending", []bson.D{ok, invalid}, "invalid pending contribution"},
		{"previous", []bson.D{ok, partner, fail}, "write denied"},
		{"recheck", []bson.D{ok, partner, current, fail}, "write denied"},
		{"incomplete on recheck", []bson.D{ok, partner, current, invalid}, "invalid pending contribution"},
		{"currency", []bson.D{ok, partner, changed}, "affiliate payment currency changed"},
		{"claim", []bson.D{ok, partner, missing, fail}, "write denied"},
		{"contribution", []bson.D{ok, partner, missing, ok, fail}, "write denied"},
		{"complete", []bson.D{ok, partner, missing, ok, ok, fail}, "write denied"},
		{"conflict limit", busy, "affiliate payment still pending"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.replies...)
			err := RecordContribution(t.Context(), db.DB, "owner", "payment", 2, "EUR", 0, 0, 0)
			if err == nil || !strings.Contains(err.Error(), tc.want) || len(db.Commands) != len(tc.replies) {
				t.Fatalf("error %v after %d commands", err, len(db.Commands))
			}
		})
	}
}

func TestCompleteContributionRejectsIncompleteOperations(t *testing.T) {
	db := testdb.Offline(t)
	for _, op := range []bson.M{
		{"next": bson.M{}, "id": "prior"},
		{"next": bson.M{}, "delta": bson.M{}},
	} {
		if err := completeContribution(t.Context(), db.DB, "owner", op); err == nil || err.Error() != "invalid pending contribution" || len(db.Commands) != 0 {
			t.Fatal(op, err)
		}
	}
}
