package service

import (
	"maps"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/util"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func previousTask(row bson.M) bson.D {
	return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: row}}
}

func TestScheduleActivity(t *testing.T) {
	for _, user := range []bson.M{nil, {"userId": "u", "status": "D"}, {"userId": "u", "profileStatus": "deleted"}} {
		if err := TouchUserActivity(t.Context(), nil, user); err != nil {
			t.Fatal(err)
		}
	}
	if err := TouchUserActivity(t.Context(), testdb.Offline(t, testdb.Failure()).DB, bson.M{"userId": "u", "workspaceGroupId": "custom"}); err == nil {
		t.Fatal("missing job group")
	}
	db := testdb.Offline(t, testdb.DuplicateKey(), previousTask(bson.M{"pendingCounterTracked": true}), previousTask(nil), testdb.Written(1))
	if err := TouchUserActivity(t.Context(), db.DB, bson.M{"userId": "u"}); err != nil {
		t.Fatal(err)
	}
	cmd := db.Commands[1]
	set := cmd.Lookup("update", "$set").Document()
	due := util.ParseExactInstant(set.Lookup("dueAtIso").StringValue())
	now := util.ParseExactInstant(set.Lookup("updatedDate").StringValue())
	if due == nil || now == nil || due.Sub(*now) != 30*24*time.Hour || cmd.Lookup("query", "taskKey").StringValue() != "user-profile-inactive-30d:u" {
		t.Fatal(cmd)
	}
	if err := ScheduleCaseFeedback(t.Context(), db.DB, "group", "case", "data"); err != nil || len(db.Commands) != 4 {
		t.Fatal(err, len(db.Commands))
	}
	if db.Commands[2].Lookup("update", "$set", "payload", "closedCase").StringValue() != "data" || db.Commands[3].Lookup("updates", "0", "q", "baseGroupId").StringValue() != "group" {
		t.Fatal(db.Commands)
	}
}

func TestMessageTaskIdempotence(t *testing.T) {
	fields := bson.M{"eventId": "e", "updatedUser": "host", "payload": bson.M{"eventTitle": "Event"}}
	old := bson.M{"eventId": "e", "createdUser": "host", "payload": fields["payload"], "baseGroupId": "group"}
	for _, update := range []bson.M{{"eventId": "other"}, {"createdUser": "other"}, {"baseGroupId": "other"}, {"payload": bson.M{"eventTitle": "different"}}, nil} {
		row := maps.Clone(old)
		maps.Copy(row, update)
		db := testdb.Offline(t, previousTask(row))
		err := persistMessageTask(t.Context(), db.DB, new("group"), "key", fields, true)
		if (err == nil) != (update == nil) || len(db.Commands) != 1 || !db.Commands[0].Lookup("update", "$set").IsZero() {
			t.Fatal(row, err, db.Commands)
		}
	}
	for _, previous := range []bson.M{nil, {"pendingCounterTracked": false}} {
		db := testdb.Offline(t, previousTask(previous), testdb.Written(1))
		if err := persistMessageTask(t.Context(), db.DB, nil, "key", fields, previous == nil); err != nil || len(db.Commands) != 2 {
			t.Fatal(err, len(db.Commands))
		}
	}
}

func TestEventChangeScheduling(t *testing.T) {
	if err := ScheduleEventLifecycleChange(t.Context(), nil, "e", nil); err == nil {
		t.Fatal("missing delivery ID")
	}
	for _, args := range []struct {
		id               string
		members, reasons []string
	}{{"", nil, nil}, {"e", nil, nil}, {"e", nil, []string{"time"}}} {
		if err := ScheduleEventDefinitionChange(t.Context(), nil, args.id, "", "", args.members, args.reasons); err != nil {
			t.Fatal(err)
		}
	}
	if err := ScheduleWatchlistChange(t.Context(), testdb.Offline(t, testdb.Failure()).DB, "e", "", "host", []string{"u"}, []string{"date"}); err == nil {
		t.Fatal("scope failure")
	}
	scope := testdb.Rows("events")
	payload := bson.M{"audienceUserIds": "u", "changeReasons": "time", "recipientScope": "event-participants", "eventTitle": "Title"}
	old := previousTask(bson.M{"eventId": "e", "createdUser": "host", "payload": payload})
	for _, audience := range []any{[]string{"u", "u"}, bson.A{"u"}} {
		work := bson.M{"id": util.UUID(), "actor": "host", "title": " Title ", "audience": audience, "notificationReason": "time"}
		db := testdb.Offline(t, scope, old)
		if err := ScheduleEventLifecycleChange(t.Context(), db.DB, "e", work); err != nil || len(db.Commands) != 2 {
			t.Fatal(err, len(db.Commands))
		}
	}
	db := testdb.Offline(t, scope, previousTask(bson.M{"pendingCounterTracked": true}))
	if err := ScheduleWatchlistChange(t.Context(), db.DB, "e", "", "", []string{"u"}, []string{"time", "time"}); err != nil {
		t.Fatal(err)
	}
	got := db.Commands[1].Lookup("update", "$set", "payload").Document()
	if got.Lookup("recipientScope").StringValue() != "event-watchers" || got.Lookup("changeReasons").StringValue() != "time" || !got.Lookup("eventTitle").IsZero() {
		t.Fatal(got)
	}
}

func TestSuspendingReminders(t *testing.T) {
	if err := SuspendEventStageReminders(t.Context(), nil, "", "host", "now"); err != nil {
		t.Fatal(err)
	}
	rows, fail := testdb.Rows(messageTasks, bson.M{"_id": "t"}), testdb.Failure()
	for _, steps := range [][]bson.D{{fail}, {rows, fail}, {rows, previousTask(bson.M{"pendingCounterTracked": true}), fail}} {
		db := testdb.Offline(t, steps...)
		if err := SuspendEventStageReminders(t.Context(), db.DB, "e", "host", "now"); err == nil || len(db.Commands) != len(steps) {
			t.Fatal(err, len(db.Commands))
		}
	}
	for _, old := range []bson.M{nil, {"pendingCounterTracked": false}, {"pendingCounterTracked": true, "baseGroupId": "g"}} {
		db := testdb.Offline(t, rows, previousTask(old), testdb.Written(1))
		if err := SuspendEventStageReminders(t.Context(), db.DB, "e", "host", "now"); err != nil || !db.Commands[1].Lookup("update", "$set", "suspended").Boolean() || (len(db.Commands) == 3) != (old["pendingCounterTracked"] == true) {
			t.Fatal(err, db.Commands)
		}
	}
}

func TestStageReminders(t *testing.T) {
	for _, event := range []bson.M{nil, {"sourceId": "e", "generated": true}} {
		if err := SyncEventStageReminders(t.Context(), nil, event, ""); err != nil {
			t.Fatal(err)
		}
	}
	empty := testdb.Rows(messageTasks)
	for _, event := range []bson.M{{"sourceId": "e", "status": "I"}, {"sourceId": "e", "cancelledAtIso": "now"}} {
		db := testdb.Offline(t, empty)
		if err := SyncEventStageReminders(t.Context(), db.DB, event, ""); err != nil || db.Commands[0].Lookup("find").StringValue() != messageTasks {
			t.Fatal(err, db.Commands)
		}
	}
	scope, fail := testdb.Rows("events"), testdb.Failure()
	event := bson.M{"sourceId": "e", "subEvents": bson.A{bson.M{}, bson.M{"startAt": "2000-01-01T10:00:00Z"}, bson.M{"startAt": "2100-01-01T10:00:00Z"}}}
	for _, steps := range [][]bson.D{{fail}, {scope, fail}, {scope, empty, fail}} {
		db := testdb.Offline(t, steps...)
		if err := SyncEventStageReminders(t.Context(), db.DB, event, ""); err == nil || len(db.Commands) != len(steps) {
			t.Fatal(err, len(db.Commands))
		}
	}
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		scheduled := previousTask(bson.M{"pendingCounterTracked": true})
		db := testdb.Offline(t, scope, empty, scheduled, empty, scheduled, testdb.Rows(messageTasks, bson.M{"_id": "completed"}), empty)
		event := bson.M{"sourceId": "e", "status": "A", "title": "Title", "startAtIso": util.ISO(now), "subEvents": bson.A{
			bson.M{"tournamentGroupCapacityMin": 2}, bson.M{"id": "s", "slotStartOffsetMinutes": 30}, bson.M{"name": " Late Stage!", "startAt": util.ISO(now.Add(4 * time.Hour))}, bson.M{"slotStartOffsetMinutes": 60},
		}}
		if err := SyncEventStageReminders(t.Context(), db.DB, event, "host"); err != nil || len(db.Commands) != 7 {
			t.Fatal(err, len(db.Commands))
		}
		if db.Commands[2].Lookup("update", "$set", "dueAtIso").StringValue() != util.ISO(now) || db.Commands[4].Lookup("update", "$set", "dueAtIso").StringValue() != util.ISO(now.Add(2*time.Hour)) {
			t.Fatal(db.Commands)
		}
		for i, key := range []string{"s", "late-stage", "stage-4"} {
			if db.Commands[6].Lookup("filter", "taskKey", "$nin", strconv.Itoa(i)).StringValue() != "event-stage-reminder:e:"+key {
				t.Fatal(db.Commands[6])
			}
		}
	})
}
