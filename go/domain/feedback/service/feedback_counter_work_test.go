package service

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func TestFeedbackIndexesAndPurge(t *testing.T) {
	w := testdb.Written(1)
	steps := []bson.D{w, w, w, w, testdb.Rows("users")}
	for i := range steps {
		replies := slices.Clone(steps)
		replies[i] = testdb.Failure()
		db := testdb.Offline(t, replies...)
		if err := EnsureFeedbackIndexes(t.Context(), db.DB); err == nil || len(db.Commands) != i+1 {
			t.Fatal(i, err, len(db.Commands))
		}
	}
	db := testdb.Offline(t, steps...)
	if err := EnsureFeedbackIndexes(t.Context(), db.DB); err != nil {
		t.Fatal(err)
	}
	if db.Commands[1].Lookup("indexes", "2", "name").StringValue() != "feedback_state_user_event" || !db.Commands[2].Lookup("indexes", "1", "unique").Boolean() {
		t.Fatal(db.Commands)
	}
	for i, steps := range [][]bson.D{{testdb.Failure()}, {w, testdb.Failure()}, {w, w}} {
		db := testdb.Offline(t, steps...)
		err := PurgeFeedback(t.Context(), db.DB, "u")
		if (err == nil) != (i == 2) || len(db.Commands) != len(steps) {
			t.Fatal(err, len(db.Commands))
		}
		if db.Commands[0].Lookup("deletes", "0", "q", "$or", "1", "targetUserId").StringValue() != "u" || len(steps) == 2 && db.Commands[1].Lookup("delete").StringValue() != states {
			t.Fatal(db.Commands)
		}
	}
}

func TestImpressionBatchBoundaries(t *testing.T) {
	users := make([]bson.M, 201)
	for i := range users {
		users[i] = bson.M{"userId": fmt.Sprint(i)}
	}
	rows := testdb.Rows("users", users...)
	events, answers, w, fail := testdb.Rows("events"), testdb.Rows("feedbackAnswers"), testdb.Written(1), testdb.Failure()
	partial := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(1), "ns": "test.users", "firstBatch": bson.A{}}}}
	for _, steps := range [][]bson.D{{rows, fail}, {rows, events, fail}, {rows, events, answers, fail}, {partial, fail}} {
		db := testdb.Offline(t, steps...)
		if err := initializeImpressionScores(t.Context(), db.DB); err == nil {
			t.Fatal("failed batch")
		}
	}
	db := testdb.Offline(t, rows, events, answers, w, events, answers, w)
	if err := initializeImpressionScores(t.Context(), db.DB); err != nil {
		t.Fatal(err)
	}
	if db.Commands[3].Lookup("updates", "199", "q", "userId").StringValue() != "199" || db.Commands[6].Lookup("updates", "0", "q", "userId").StringValue() != "200" {
		t.Fatal("unexpected batch boundary")
	}
	fixture := testdb.Offline(t, rows)
	registry := bson.NewRegistry()
	badRow := errors.New("bad user row")
	registry.RegisterTypeDecoder(reflect.TypeFor[bson.M](), bson.ValueDecoderFunc(func(bson.DecodeContext, bson.ValueReader, reflect.Value) error { return badRow }))
	if err := initializeImpressionScores(t.Context(), fixture.DB.Client().Database("test", options.Database().SetRegistry(registry))); !errors.Is(err, badRow) {
		t.Fatal(err)
	}
}

func TestFinishCounterChange(t *testing.T) {
	prepareChange(nil, nil)
	for _, state := range []bson.M{{"counterChangeId": "x"}, {"counterChange": bson.M{"id": "x"}}, {"counterChangeId": "x", "counterChange": bson.M{"id": "x"}}} {
		if err := finishChange(t.Context(), nil, state); err == nil {
			t.Fatal(state)
		}
	}
	for _, v := range []any{int32(2), int64(2)} {
		row := bson.M{"version": v}
		prepareChange(row, bson.M{"u": bson.M{"pending": 1}})
		id := row["counterChangeId"].(string)
		db := testdb.Offline(t, testdb.Written(1), testdb.Written(1))
		if err := finishPrevious(t.Context(), db.DB, row); err != nil || row["version"] != int64(3) || row["counterChange"] != nil || row["counterChangeId"] != nil {
			t.Fatal(err, row)
		}
		if db.Commands[1].Lookup("updates", "0", "q", "counterChangeId").StringValue() != id {
			t.Fatal(db.Commands)
		}
	}
	if err := finishPrevious(t.Context(), nil, bson.M{"counterChange": false}); err == nil {
		t.Fatal("invalid receipt")
	}
}

func TestRecoverFeedbackCounters(t *testing.T) {
	WatchFeedbackCounters(&changes.Changes{}, nil)
	empty, fail, w := testdb.Rows(states), testdb.Failure(), testdb.Written(1)
	invalid := testdb.Rows(states, bson.M{"counterChangeId": "bad"})
	row := bson.M{}
	prepareChange(row, bson.M{"u": bson.M{"pending": 1}})
	for _, tc := range []struct {
		steps         []bson.D
		retry, failed bool
	}{
		{[]bson.D{fail}, false, true},
		{[]bson.D{empty}, false, false},
		{[]bson.D{invalid, fail}, false, true},
		{[]bson.D{invalid, invalid}, true, false},
		{[]bson.D{testdb.Rows(states, row), w, w, empty}, false, false},
	} {
		db := testdb.Offline(t, tc.steps...)
		start := time.Now()
		due, err := feedbackCounters(db.DB).Run(t.Context())
		if (err != nil) != tc.failed || due.IsZero() == tc.retry || len(db.Commands) != len(tc.steps) {
			t.Fatal(due, err, len(db.Commands))
		}
		if tc.retry && (due.Before(start.Add(10*time.Second)) || due.After(time.Now().Add(10*time.Second))) {
			t.Fatal(due)
		}
	}
}
