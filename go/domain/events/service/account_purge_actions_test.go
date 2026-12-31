package service

import (
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestEventAuditAndPurge(t *testing.T) {
	ctx := t.Context()
	ok := testdb.Written(1)
	db := testdb.Offline(t, ok, ok, ok, ok, ok, ok)
	r := CheckInResult{Event: bson.M{"sourceId": "e"}, Ticket: bson.M{"_id": "ticket", "holderUserId": "holder", "usedByUserId": "first"}}
	if err := r.RecordReplay(ctx, db.DB, "second", time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	doc := db.Commands[0].Lookup("documents", "0").Document()
	if doc.Lookup("originalUsedByUserId").StringValue() != "first" || doc.Lookup("actorUserId").StringValue() != "second" || doc.Lookup("ticketId").StringValue() != "ticket" {
		t.Fatal(doc)
	}
	if AnonymizeTicketAudit(ctx, db.DB, "holder") != nil || AnonymizeSchedulerMarkers(ctx, db.DB, "holder") != nil || PurgeLeaderboard(ctx, db.DB, "holder") != nil {
		t.Fatal(db.Commands)
	}
	for i, key := range []string{"holderUserId", "actorUserId", "originalUsedByUserId", "updatedUser"} {
		if db.Commands[i+1].Lookup("updates", "0", "u", "$set", key).StringValue() != "deleted-user" {
			t.Fatal(db.Commands[i+1])
		}
	}
	if db.Commands[5].Lookup("delete").StringValue() != "eventLeaderboardEntries" {
		t.Fatal(db.Commands[5])
	}
}
