package service

import (
	"slices"
	"testing"

	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func offsetReply(value string) bson.D {
	return testdb.Rows("adminStats", bson.M{"lastTelemetryStreamId": value})
}

func TestTelemetryOffsets(t *testing.T) {
	fail, w, empty := testdb.Failure(), testdb.Written(1), testdb.Rows("adminStats")
	for _, steps := range [][]bson.D{{fail}, {w, w}} {
		db := testdb.Offline(t, steps...)
		if err := EnsureTelemetryIndexes(t.Context(), db.DB); (err == nil) != (len(steps) == 2) || !db.Commands[0].Lookup("indexes", "0", "unique").Boolean() {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		steps []bson.D
		want  string
	}{
		{[]bson.D{fail}, ""}, {[]bson.D{empty, fail}, ""}, {[]bson.D{empty, offsetReply("1-0")}, "0-0"},
		{[]bson.D{offsetReply("10-0"), offsetReply("9-0")}, "9-0"}, {[]bson.D{offsetReply("2-9"), offsetReply("2-12")}, "2-9"},
	} {
		got, err := initialOffset(t.Context(), testdb.Offline(t, tc.steps...).DB, "global")
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Fatal(got, err)
		}
	}
}

func TestScopedEvents(t *testing.T) {
	records := []redis.StreamRecord{
		{ID: "1-0", Payload: `{"eventKey":"old"}`},
		{ID: "1-1", Payload: "{"}, {ID: "1-2", Payload: "{}"},
		{ID: "1-3", Payload: `{"eventKey":"tagged","actorUserId":"a","domain":"jobs","tags":{"baseGroupId":"global"}}`},
		{ID: "1-4", Payload: `{"eventKey":"hidden","actorUserId":"a"}`},
		{ID: "1-5", Payload: `{"eventKey":"other","actorUserId":"b"}`},
		{ID: "1-6", Payload: `{"eventKey":"job","actorUserId":"b","domain":"jobs"}`},
		{ID: "1-7", Payload: `{"eventKey":"anonymous"}`},
	}
	users := testdb.Rows("users", bson.M{"userId": "a", "workspaceGroupId": "custom"}, bson.M{"userId": "b", "workspaceGroupId": groups.BaseIDs[0]})
	db := testdb.Offline(t, users, users)
	got, err := scopedEvents(t.Context(), db.DB, "global", records, "1-4", "1-0")
	if err != nil || !slices.Equal(got.ids, []string{"1-3", "1-7"}) || got.after("1-7") != nil || got.after("1-4")[0].EventKey != "anonymous" {
		t.Fatal(got, err)
	}
	got, err = scopedEvents(t.Context(), db.DB, groups.BaseIDs[0], records, "1-0", "1-2")
	if err != nil || !slices.Equal(got.ids, []string{"1-5", "1-6"}) || len(db.Commands) != 2 {
		t.Fatal(got, err)
	}
}

func TestApplyTelemetry(t *testing.T) {
	fail, w := testdb.Failure(), testdb.Written(1)
	none := testdb.Rows("users")
	has := testdb.Rows("users", bson.M{"_id": "admin"})
	stats, monitor := testdb.Rows("adminStats"), testdb.Rows("adminMonitoring")
	current := offsetReply("2-0")
	records := []redis.StreamRecord{{ID: "2-0", Payload: `{"eventKey":"event.created"}`}}
	actor := []redis.StreamRecord{{ID: "2-0", Payload: `{"eventKey":"event.created","actorUserId":"actor"}`}}
	unchanged := testdb.Rows("adminMonitoring", bson.M{"nodeCounters": bson.M{"queues.rules.failed": 0, "queues.recompute.pending": 0, "queues.recompute.running": 0, "queues.recompute.failed": 0, "queues.outbox.pending": 0, "queues.outbox.running": 0, "queues.outbox.failed": 0, "queues.outbox.sent": 0}})
	for _, tc := range []struct {
		name    string
		records []redis.StreamRecord
		derived bool
		steps   []bson.D
		failed  bool
	}{
		{"profile lookup", nil, false, []bson.D{fail}, true},
		{"idle", nil, false, []bson.D{none}, false},
		{"stats read", nil, true, []bson.D{none, fail}, true},
		{"monitor read", nil, false, []bson.D{has, fail}, true},
		{"actors", actor, false, []bson.D{none, stats, monitor, fail}, true},
		{"profiles", nil, true, []bson.D{none, stats, fail}, true},
		{"graph", nil, true, []bson.D{none, stats, testdb.Rows("users", bson.M{"userId": "u"}), fail}, true},
		{"cold", nil, true, []bson.D{none, stats, none, w}, false},
		{"warm", records, true, []bson.D{none, stats, monitor, none, w, w}, false},
		{"stats write", records, false, []bson.D{none, stats, monitor, fail}, true},
		{"monitor write", records, false, []bson.D{none, current, monitor, fail}, true},
		{"current", records, false, []bson.D{none, current, current}, false},
		{"queues", nil, false, []bson.D{has, monitor, fail}, true},
		{"queue change", nil, false, []bson.D{has, monitor, none, none, none, w, w}, false},
		{"same queues", nil, false, []bson.D{has, unchanged, none, none, none, w}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			err := applyTelemetry(t.Context(), db.DB, nil, tc.records, tc.derived, "community")
			if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands), len(tc.steps))
			}
		})
	}
	db := testdb.Offline(t, none, offsetReply("1-0"), monitor, w, w)
	if err := applyTelemetry(t.Context(), db.DB, nil, append(records, redis.StreamRecord{ID: "2-1", Payload: "{"}), false, ""); err != nil {
		t.Fatal(err)
	}
	for i := 3; i <= 4; i++ {
		update := db.Commands[i].Lookup("updates", "0").Document()
		if update.Lookup("u", "$set", "lastTelemetryStreamId").StringValue() != "2-1" || update.Lookup("u", "$set", "counters", "event.created").AsInt64() != 1 {
			t.Fatal(update)
		}
		if i == 3 && update.Lookup("q", "lastTelemetryStreamId").StringValue() != "1-0" || i == 4 && update.Lookup("q", "lastTelemetryStreamId", "$in", "1").StringValue() != "" {
			t.Fatal(update)
		}
	}
}
