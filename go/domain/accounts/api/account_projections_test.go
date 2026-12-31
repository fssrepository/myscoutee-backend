package api

import (
	"maps"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestFollowingBoundary(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	event := bson.M{"sourceId": "e", "creatorUserId": "host", "status": "A", "startAtIso": "2026-01-02T00:00:00Z"}
	for _, override := range []bson.M{
		{"status": "T"}, {"generated": true}, {"eventType": "Tournament-Room"}, {"parentEventId": "series"}, {"sourceId": " "}, {"creatorUserId": "me"},
		{"visibility": "Invitation only"}, {"visibility": "Friends only"}, {"endAtIso": "invalid"}, {"endAtIso": "2026-01-01T00:00:00Z"},
	} {
		row := maps.Clone(event)
		maps.Copy(row, override)
		if got := FollowingBoundary(row, "me", nil, now); got != nil {
			t.Fatal(row, got)
		}
	}
	if got := FollowingBoundary(event, "me", nil, now); got == nil || got.Sub(now) != 24*time.Hour {
		t.Fatal(got)
	}
	event["visibility"] = "Friends only"
	event["endAtIso"] = "2026-01-03T00:00:00Z"
	if got := FollowingBoundary(event, "me", map[string]bool{"host": true}, now); got == nil || got.Sub(now) != 48*time.Hour {
		t.Fatal(got)
	}
}

func TestProjectMeetings(t *testing.T) {
	if err := ProjectMeetings(t.Context(), nil, nil); err != nil {
		t.Fatal(err)
	}
	db := testdb.Offline(t, testdb.Written(2), testdb.Failure())
	batch := []Meeting{{"a", "b", "e", "$literal", 500}, {"b", "c", "other", "name", 700}}
	if err := ProjectMeetings(t.Context(), db.DB, batch); err != nil {
		t.Fatal(err)
	}
	cmd := db.Commands[0]
	set := cmd.Lookup("updates", "0", "u", "0", "$set").Document()
	if cmd.Lookup("ordered").Boolean() || !cmd.Lookup("updates", "1", "upsert").Boolean() || set.Lookup("lastEventName", "$cond", "1", "$literal").StringValue() != "$literal" || set.Lookup("firstEventId", "$cond", "0", "$or", "1", "$lt", "0").DateTime() != 500 || set.Lookup("lastEventId", "$cond", "0", "$or", "1", "$gt", "1").StringValue() != "$lastMetAt" {
		t.Fatal(cmd)
	}
	if err := ProjectMeetings(t.Context(), db.DB, batch); err == nil {
		t.Fatal("write failed")
	}
}

func TestActivityRateVisibility(t *testing.T) {
	if !GameEnabled(nil) || GameEnabled(bson.M{"gameSettings": bson.M{"enabled": false}}) {
		t.Fatal("game preference")
	}
	for _, row := range []bson.M{nil, {"userId": "u"}, {"userId": "u", "operator": true, "age": 18}, {"userId": "u", "profileStatus": "blocked", "name": "user"}} {
		if ActivityRateVisible(row) {
			t.Fatal(row)
		}
	}
	for key, value := range (bson.M{"name": "User", "age": 18, "locationCoordinates": bson.M{}, "images": bson.A{"image"}}) {
		if !ActivityRateVisible(bson.M{"userId": "u", key: value}) {
			t.Fatal(key)
		}
	}
	at := func(longitude float64) bson.M {
		return bson.M{"locationCoordinates": bson.M{"latitude": 0.0, "longitude": longitude}}
	}
	if Distance(at(0), nil) != nil || Distance(at(0), at(1)) != 111.2 {
		t.Fatal("distance")
	}
}
