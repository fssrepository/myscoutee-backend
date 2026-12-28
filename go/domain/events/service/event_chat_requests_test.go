package service

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestEventInvitationSchedulerFields(t *testing.T) {
	mock := testdb.Offline(t, testdb.Rows("events"))
	if _, err := schedulerEvents(t.Context(), mock.DB, bson.M{}, false); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"endAtIso", "generated", "cancelledAtIso"} {
		if mock.Commands[0].Lookup("projection", field).Type == 0 {
			t.Errorf("automatic invitations need event field %s", field)
		}
	}
}

func TestEventInvitationRequests(t *testing.T) {
	ctx := t.Context()
	mock := testdb.Offline(t, testdb.Written(2), testdb.Written(1), testdb.Written(1), testdb.Written(1))
	event := bson.M{"sourceId": "evt", "title": "Dinner", "status": "A", "endAtIso": "2027-03-08T10:00:00Z"}
	if err := writeEventRequests(ctx, mock.DB, event, []string{"a", "host", "b", "a"}, "host", "now"); err != nil {
		t.Fatal(err)
	}
	write := mock.Commands[0]
	rows, err := write.Lookup("updates").Array().Values()
	if err != nil || len(rows) != 2 || write.Lookup("update").StringValue() != "chatAccess" {
		t.Fatal(write, err)
	}
	for i, status := range []string{"approved", "rejected"} {
		row := rows[i].Document()
		set := row.Lookup("u", "$set").Document()
		uid := set.Lookup("rightUserId").StringValue()
		key := "event:3:evt" + uid
		if uid == "host" || row.Lookup("q", "_id").StringValue() != key || !row.Lookup("upsert").Boolean() ||
			set.Lookup("requestedBy").StringValue() != "host" || set.Lookup("message").StringValue() != "Dinner" ||
			set.Lookup("expiresAtIso").StringValue() != event["endAtIso"] ||
			set.Lookup("status").StringValue() != "pending" || set.Lookup("eventId").StringValue() != "evt" {
			t.Fatal(row)
		}
		if err := decideEventRequest(ctx, mock.DB, "evt", uid, status); err != nil {
			t.Fatal(err)
		}
		change := mock.Commands[i+1].Lookup("updates", "0").Document()
		if change.Lookup("q", "_id").StringValue() != key || change.Lookup("q", "status").StringValue() != "pending" || change.Lookup("u", "$set", "status").StringValue() != status {
			t.Fatal(change)
		}
	}
	if err := decideEventRequest(ctx, mock.DB, "evt", "", "archived"); err != nil {
		t.Fatal(err)
	}
	cancel := mock.Commands[3].Lookup("updates", "0", "q").Document()
	if cancel.Lookup("eventId").StringValue() != "evt" || cancel.Lookup("_id").Type != 0 {
		t.Fatal(cancel)
	}
}

func TestEventInvitationSkipsDraftAndGeneratedRooms(t *testing.T) {
	for _, event := range []bson.M{{"sourceId": "e", "status": "DR"}, {"sourceId": "e", "generated": true}, {"sourceId": "e", "cancelledAtIso": "now"}} {
		if err := writeEventRequests(t.Context(), nil, event, []string{"guest"}, "host", "now"); err != nil {
			t.Fatal(err)
		}
	}
}
