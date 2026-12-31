package repository

import (
	"errors"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/common/measurement"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestReadEvidenceMerge(t *testing.T) {
	rows := func(items ...bson.M) bson.D { return testdb.Rows("events", items...) }
	a, b := bson.M{"userId": "a", "sourceId": "first"}, bson.M{"userId": "b", "sourceId": "second"}
	verified := bson.M{"actionType": "verified-attendance", "userId": "b", "eventId": "ok", "sourceId": "third"}
	rejected := bson.M{"actionType": "verified-attendance", "userId": "b", "eventId": "no"}
	db := testdb.Offline(t, rows(b), rows(a), rows(bson.M{"userId": "z"}), rows(), rows(), rows(rejected, verified), rows(a, b), rows(bson.M{"ownerId": "ok", "userId": "b"}))
	empty := testdb.Offline(t, rows(), rows(), rows(), rows(), rows(), rows())
	if err := ReadEvidence(t.Context(), empty.DB, "start", "end", func(measurement.Evidence) error { return errors.New("unexpected evidence") }); err != nil || len(empty.Commands) != 6 {
		t.Fatal(err, len(empty.Commands))
	}
	var got []string
	err := ReadEvidence(t.Context(), db.DB, "start", "end", func(row measurement.Evidence) error { got = append(got, row.Source); return nil })
	if err != nil || !slices.Equal(got, []string{"first", "second", "third"}) {
		t.Fatal(got, err)
	}

	batch := make([]bson.M, measurement.BatchSize+1)
	for i := range batch {
		batch[i] = a
	}
	db = testdb.Offline(t, rows(batch...), rows(), rows(), rows(), rows(), rows(), rows(a), rows(a))
	n := 0
	err = ReadEvidence(t.Context(), db.DB, "start", "end", func(row measurement.Evidence) error { n++; return nil })
	if err != nil || n != len(batch) || len(db.Commands) != 8 {
		t.Fatal(n, err, len(db.Commands))
	}
}

func TestReadEvidenceFailures(t *testing.T) {
	rows := func(items ...bson.M) bson.D { return testdb.Rows("events", items...) }
	none, fail := rows(), testdb.Failure()
	invalid := bson.M{"userId": bson.A{}}
	a := bson.M{"userId": "a", "actionType": "verified-attendance", "eventId": "e"}
	stop := errors.New("stop")
	for _, tc := range []struct {
		name  string
		steps []bson.D
	}{
		{"open", []bson.D{fail}}, {"head", []bson.D{rows(invalid)}},
		{"next", []bson.D{rows(a, invalid), none, none, none, none, none}},
		{"eligibility", []bson.D{rows(a), none, none, none, none, none, fail}},
		{"verification", []bson.D{rows(a), none, none, none, none, none, rows(a), fail}},
		{"consumer", []bson.D{rows(a), none, none, none, none, none, rows(a), rows(bson.M{"userId": "a", "ownerId": "e"})}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			err := ReadEvidence(t.Context(), db.DB, "start", "end", func(measurement.Evidence) error { return stop })
			if err == nil || errors.Is(err, stop) != (tc.name == "consumer") || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
		})
	}
}
