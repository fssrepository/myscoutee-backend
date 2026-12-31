package service

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func rateRows(rows ...bson.M) bson.D { return testdb.Rows("userRates", rows...) }
func ratingDB(t *testing.T, steps ...bson.D) *testdb.Mock {
	t.Helper()
	db := testdb.Offline(t)
	db.Respond = func(cmd string, body bson.M) bson.D {
		if i := len(db.Commands) - 1; i < len(steps) {
			return steps[i]
		}
		switch cmd {
		case "find", "aggregate":
			return testdb.Rows(body[cmd].(string))
		case "insert", "delete", "update", "createIndexes":
			return testdb.Written(1)
		}
		t.Fatalf("unexpected %s", cmd)
		return nil
	}
	return db
}
func ratePair(a, b string) bson.M {
	return bson.M{"mode": "pair", "ownerUserId": "voter", "relatedUserId": a, "secondaryRelatedUserId": b, "scoreGiven": 7, "updatedDate": "2025-01-02T10:00:00Z"}
}
func rateSingle(a, b string) bson.M {
	return bson.M{"mode": "single", "ownerUserId": a, "relatedUserId": b, "scoreGiven": 8, "scoreReceived": 5, "updatedDate": "2025-01-01T10:00:00Z"}
}

func TestInitializeAndPurgeRatings(t *testing.T) {
	ctx := t.Context()
	none, fail, w := rateRows(), testdb.Failure(), testdb.Written(1)
	steps := []bson.D{w, w, w, none, none, none, none}
	for i := range steps {
		db := testdb.Offline(t, append(slices.Clone(steps[:i]), fail)...)
		if err := InitializeRatings(ctx, db.DB); err == nil || len(db.Commands) != i+1 {
			t.Fatal(i, err, len(db.Commands))
		}
	}
	db := testdb.Offline(t, steps...)
	if err := InitializeRatings(ctx, db.DB); err != nil || len(db.Commands) != 7 || !db.Commands[0].Lookup("indexes", "0", "unique").Boolean() {
		t.Fatal(err)
	}
	pairs := rateRows(ratePair("u", "a"), ratePair("a", "u"), ratePair("", "b"), ratePair("a", ""), ratePair("a", "b"))
	for _, tc := range []struct {
		steps []bson.D
		fail  bool
	}{
		{[]bson.D{fail}, true}, {[]bson.D{none, fail}, true}, {[]bson.D{none, w}, false}, {[]bson.D{pairs, w, none}, false},
	} {
		db := testdb.Offline(t, tc.steps...)
		if err := PurgeRatings(ctx, db.DB, "u"); (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
			t.Fatal(err, len(db.Commands))
		}
		if len(db.Commands) == 3 {
			ids, _ := db.Commands[2].Lookup("pipeline", "0", "$match", "relatedUserId", "$in").Array().Values()
			if len(ids) != 2 {
				t.Fatal(ids)
			}
		}
	}
	db = testdb.Offline(t, fail, w, w, w, w, rateRows(bson.M{"n": 1}))
	if PurgeTasks(ctx, db.DB, "u") == nil || PurgeTasks(ctx, db.DB, "u") != nil || PurgeEdges(ctx, db.DB, "u") != nil || AnonymizeAuthors(ctx, db.DB, "u") != nil {
		t.Fatal(db.Commands)
	}
	if got, err := HasPositiveCampaignRating(ctx, db.DB, "c", "v", "o"); err != nil || !got {
		t.Fatal(got, err, len(db.Commands))
	}
}

func TestRebuildPairBatches(t *testing.T) {
	ctx := t.Context()
	if err := RebuildPairRatings(ctx, testdb.Offline(t).DB, []string{}); err != nil {
		t.Fatal(err)
	}
	bad := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"ns": "test.userRates", "id": int64(1), "firstBatch": bson.A{}}}}
	if err := RebuildPairRatings(ctx, testdb.Offline(t, bad, testdb.Failure(), testdb.Written(1)).DB, nil); err == nil {
		t.Fatal("cursor failure lost")
	}
	reg := bson.NewRegistry()
	want := errors.New("bad rate")
	reg.RegisterTypeDecoder(reflect.TypeFor[bson.M](), bson.ValueDecoderFunc(func(bson.DecodeContext, bson.ValueReader, reflect.Value) error { return want }))
	malformed := testdb.Offline(t, rateRows(bson.M{})).DB.Client().Database("test", options.Database().SetRegistry(reg))
	if err := RebuildPairRatings(ctx, malformed, nil); !errors.Is(err, want) {
		t.Fatal(err)
	}
	rows := []bson.M{{}}
	for i := range 250 {
		rows = append(rows, ratePair("a", strconv.Itoa(i)))
	}
	rows = append(rows, ratePair("a", "249"), ratePair("a", "250"))
	batch := rateRows(rows...)
	for _, failed := range []bool{false, true} {
		reply := testdb.Written(250)
		if failed {
			reply = testdb.Failure()
		}
		db := testdb.Offline(t, batch, reply, testdb.Written(1))
		if err := RebuildPairRatings(ctx, db.DB, nil); (err != nil) != failed {
			t.Fatal(err)
		}
		writes, _ := db.Commands[1].Lookup("updates").Array().Values()
		if len(writes) != 250 || !failed && len(db.Commands) != 3 {
			t.Fatal(len(writes), len(db.Commands))
		}
	}
}

func TestHomeRatingExclusions(t *testing.T) {
	fail := testdb.Failure()
	pair := ratePair("b", "a")
	single := rateSingle("voter", "c")
	met := bson.M{"ownerUserId": "voter", "relatedUserId": "d", "met": true}
	rates := rateRows(pair, single, met, ratePair("voter", "voter"), bson.M{})
	users := rateRows(bson.M{"userId": "voter"}, bson.M{"userId": "empty"})
	if err := backfillHomeRatings(t.Context(), testdb.Offline(t, users, fail).DB); err == nil {
		t.Fatal("rate read failed")
	}
	db := testdb.Offline(t, users, rates, testdb.Written(2))
	if err := backfillHomeRatings(t.Context(), db.DB); err != nil {
		t.Fatal(err)
	}
	updates := db.Commands[2].Lookup("updates").Array()
	first := updates.Index(0).Document()
	if first.Lookup("u", "$set", "homeGameRatedPairKeys", "0").StringValue() != "a:b" || first.Lookup("u", "$max", "homeGameLastRateActivityMs").AsInt64() <= 0 || updates.Index(1).Document().Lookup("u", "$max").Type != 0 {
		t.Fatal(updates)
	}
	db = testdb.Offline(t, rates, testdb.Written(3))
	if err := refreshHomeRatings(t.Context(), db.DB, []string{"voter"}, []bson.M{pair}); err != nil {
		t.Fatal(err)
	}
	writes, _ := db.Commands[1].Lookup("updates").Array().Values()
	if len(writes) != 3 || writes[1].Document().Lookup("u", "$set").Type != 0 {
		t.Fatal(writes)
	}
}
