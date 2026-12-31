package service

import (
	"context"
	"errors"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"slices"
	"strconv"
	"testing"
)

const metAt = "2025-01-02T10:00:00Z"

func TestCampaignEvidence(t *testing.T) {
	ctx := t.Context()
	if votes, dates, err := CampaignEvidence(ctx, nil, "a", "", nil); err != nil || len(votes)+len(dates) != 0 {
		t.Fatal(votes, dates, err)
	}
	first, latest := rateSingle("a", "b"), rateSingle("a", "b")
	first["campaignId"] = "c"
	latest["campaignId"], latest["updatedDate"], latest["scoreGiven"] = "c", metAt, 9
	latest["ratingSnapshots"] = bson.M{"a": bson.M{"average": 9, "private": true}}
	rows := rateRows(bson.M{}, bson.M{"campaignId": "c", "mode": "pair"}, first, latest, first, bson.M{"campaignId": "c", "mode": "single", "ownerUserId": "b", "createdDate": "2025-01-03T10:00:00Z"}, bson.M{"campaignId": "c", "mode": "single", "ownerUserId": "a"})
	db := testdb.Offline(t, testdb.Failure(), rows, rows)
	if _, _, err := CampaignEvidence(ctx, db.DB, "a", "b", nil); err == nil {
		t.Fatal("read failure lost")
	}
	for _, target := range []string{"", "b"} {
		votes, dates, err := CampaignEvidence(ctx, db.DB, "a", target, []string{"c"})
		if err != nil || votes["c"].Score != 9 || votes["c"].Snapshot.(bson.M)["private"] != nil {
			t.Fatal(votes, err)
		}
		if target != "" && dates["c"].Day() != 3 || target == "" && len(dates) != 0 {
			t.Fatal(dates)
		}
	}
}

func TestRecordMeetingTables(t *testing.T) {
	ctx := t.Context()
	if err := RecordMeetings(ctx, nil, "e", "Title", "invalid", nil, nil); err == nil {
		t.Fatal("invalid stamp accepted")
	}
	if err := RecordMeetings(ctx, nil, "e", "Title", metAt, [][]string{{"alone"}}, nil); err != nil {
		t.Fatal(err)
	}
	tables := [][]string{{"b", "a"}, {"a", "b"}, {"c", "b"}}
	if err := RecordMeetings(ctx, testdb.Offline(t, testdb.Failure()).DB, "e", "Title", metAt, tables, nil); err == nil {
		t.Fatal("write error lost")
	}
	db := ratingDB(t)
	if err := RecordMeetings(ctx, db.DB, "e", "Title", metAt, tables, nil); err != nil {
		t.Fatal(err)
	}
	writes, _ := db.Commands[0].Lookup("updates").Array().Values()
	if len(writes) != 2 || writes[0].Document().Lookup("u", "$setOnInsert", "syncKey").StringValue() != "event-met:1:e:1:a:b" {
		t.Fatal(writes)
	}
	ids := []string{}
	for i := range 33 {
		ids = append(ids, strconv.Itoa(i))
	}
	for _, failed := range []bool{false, true} {
		reply := testdb.Written(500)
		if failed {
			reply = testdb.Failure()
		}
		db := ratingDB(t, reply)
		if err := RecordMeetings(ctx, db.DB, "e", "Title", metAt, [][]string{ids}, nil); (err != nil) != failed {
			t.Fatal(err)
		}
		if !failed {
			remaining, _ := db.Commands[1].Lookup("updates").Array().Values()
			if len(remaining) != 28 {
				t.Fatal(len(remaining))
			}
		}
	}
}

func TestProjectMeetings(t *testing.T) {
	ctx := t.Context()
	ids := []string{"a", "b"}
	fail := testdb.Failure()
	a := rateSingle("a", "b")
	a["met"] = true
	others := []bson.M{{}, {"met": true, "ownerUserId": "other"}, {"met": true, "ownerUserId": "a", "relatedUserId": "other"}}
	meeting := rateRows(append(others, a)...)
	for _, steps := range [][]bson.D{{fail}, {meeting, fail}, {rateRows(others...), fail}} {
		if err := projectRecordedMeetings(ctx, testdb.Offline(t, steps...).DB, ids, nil); err == nil {
			t.Fatal("projection error lost")
		}
	}
	profiles := rateRows(bson.M{"userId": "a"})
	var refreshed []string
	refresh := func(_ context.Context, _ *mongo.Database, viewers []string) error { refreshed = viewers; return nil }
	db := ratingDB(t, meeting, profiles)
	if err := projectRecordedMeetings(ctx, db.DB, ids, refresh); err != nil || !slices.Equal(refreshed, ids) {
		t.Fatal(err, refreshed)
	}
	db = ratingDB(t, meeting, profiles)
	respond := db.Respond
	db.Respond = func(cmd string, body bson.M) bson.D {
		if cmd == "insert" && body["insert"] == "affinityRecomputeTasks" {
			return fail
		}
		return respond(cmd, body)
	}
	if err := projectRecordedMeetings(ctx, db.DB, ids, refresh); err == nil {
		t.Fatal("user update error lost")
	}
	refreshError := errors.New("refresh failed")
	if err := projectRecordedMeetings(ctx, ratingDB(t, meeting).DB, ids, func(context.Context, *mongo.Database, []string) error { return refreshError }); !errors.Is(err, refreshError) {
		t.Fatal(err)
	}
}

func TestRatingSideEffects(t *testing.T) {
	ctx := t.Context()
	fail := testdb.Failure()
	a := rateSingle("a", "b")
	a["met"] = true
	bad := rateSingle("a", "a")
	bad["met"] = true
	skipped := []bson.M{ratePair("a", "b"), rateSingle("a", "b"), {"mode": "single", "met": true}, {"mode": "single", "met": true, "scoreGiven": 1}, bad}
	if err := projectMutualMeetings(ctx, nil, skipped, nil); err != nil {
		t.Fatal(err)
	}
	for _, r := range []bson.M{a, {"scoreGiven": 0}, rateSingle("a", "a")} {
		if err := notifyRating(ctx, jobs.Outbox{}, r, 8); err != nil {
			t.Fatal(err)
		}
	}
	if err := notifyRating(ctx, jobs.Outbox{}, rateSingle("a", "a"), 0); err != nil {
		t.Fatal(err)
	}
	box := func() jobs.Outbox { return jobs.Outbox{DB: testdb.Offline(t, fail).DB} }
	if err := finishRatings(ctx, box(), []bson.M{a}, nil, map[string]bson.M{"a": {"userId": "a"}}, nil, nil); err == nil {
		t.Fatal("enqueue failure lost")
	}
	if err := finishRatings(ctx, box(), []bson.M{a}, nil, nil, nil, nil); err == nil {
		t.Fatal("meeting projection failure lost")
	}
	if err := notifyRating(ctx, box(), a, 0); err == nil {
		t.Fatal("delivery error lost")
	}
	b := rateSingle("a", "b")
	b["campaignId"] = "event"
	if err := finishRatings(ctx, box(), []bson.M{b}, []float64{0}, nil, nil, nil); err == nil {
		t.Fatal("delivery failure lost")
	}
	if err := finishRatings(ctx, jobs.Outbox{}, []bson.M{b}, []float64{8}, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
}
