package service

import (
	"maps"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestTicketSnapshotSelection(t *testing.T) {
	if got, err := TicketSnapshots(t.Context(), nil, nil); err != nil || got != nil {
		t.Fatal(got, err)
	}
	valid := bson.M{"eventId": "e", "code": "a", "holderUserId": "u"}
	tickets := eventRows(valid, valid)
	fail := testdb.Failure()
	for _, tc := range []struct {
		steps []bson.D
		fail  bool
		size  int
	}{
		{[]bson.D{fail}, true, 0}, {[]bson.D{eventRows(bson.M{}, bson.M{"eventId": "e"}, bson.M{"eventId": "e", "code": "c"})}, false, 0},
		{[]bson.D{tickets, fail}, true, 0},
		{[]bson.D{tickets, eventRows(bson.M{}, bson.M{"ownerUserId": "u", "cancelledAtIso": "now"}, bson.M{"sourceId": "e", "ownerUserId": "u", "updatedDate": "2026-01-02"}, bson.M{"sourceId": "e", "ownerUserId": "u", "updatedDate": "2026-01-01"})}, false, 1},
	} {
		db := testdb.Offline(t, tc.steps...)
		got, err := TicketSnapshots(t.Context(), db.DB, []string{"u"})
		if (err != nil) != tc.fail || len(got) != tc.size || len(got) > 0 && got[0].Event["updatedDate"] != "2026-01-02" {
			t.Fatal(got, err)
		}
	}
}

func TestParticipationReconciliation(t *testing.T) {
	ctx := t.Context()
	if SyncParticipation(ctx, nil, "", "u") != nil || SyncParticipation(ctx, nil, "e", "") != nil {
		t.Fatal("empty keys")
	}
	fail, ok, none := testdb.Failure(), testdb.Written(1), eventRows()
	rows := eventRows(bson.M{}, bson.M{"ownerUserId": "u", "creatorUserId": "c"}, bson.M{"_id": "main", "ownerUserId": "c", "creatorUserId": "c", "updatedDate": "2026-01-02"}, bson.M{"ownerUserId": "c", "creatorUserId": "c", "updatedDate": "2026-01-01"}, bson.M{"ownerUserId": "u"})
	source := eventRows(bson.M{"sourceId": "e", "creatorUserId": "c", "status": "A", "ticketing": true, "approvalRequired": true})
	roster := eventRows(bson.M{}, bson.M{"userId": "gone", "status": "removed"}, bson.M{"userId": "c", "status": "pending"}, bson.M{"userId": "u", "status": "accepted"}, bson.M{"userId": "p", "status": "pending"})
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		failed bool
	}{
		{"read", []bson.D{fail}, true}, {"none", []bson.D{none}, false}, {"source", []bson.D{rows, fail}, true},
		{"members", []bson.D{rows, source, fail}, true}, {"overlay", []bson.D{rows, source, roster, fail}, true},
		{"creator", []bson.D{rows, source, roster, none, fail}, true},
		{"ineligible", []bson.D{rows, eventRows(bson.M{}), none, none, none}, false},
		{"admin", []bson.D{rows, eventRows(bson.M{"admins": bson.A{"u"}}), roster, none, none}, false},
		{"disabled", []bson.D{rows, eventRows(bson.M{}), roster, none, none}, false},
		{"inactive", []bson.D{rows, eventRows(bson.M{"ticketing": true}), roster, none, none}, false},
		{"all", []bson.D{rows, source, roster, none, eventRows(bson.M{"workspaceGroupId": "w"}), ok, eventRows(bson.M{"status": "A", "holderUserId": "u"})}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			var err error
			if tc.name == "all" {
				err = reconcileParticipation(ctx, db.DB, "e", nil)
			} else {
				err = SyncParticipation(ctx, db.DB, "e", "u")
			}
			if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
			if tc.name == "all" {
				update := db.Commands[5].Lookup("updates", "0").Document()
				set := update.Lookup("u", "$set").Document()
				if db.Commands[1].Lookup("filter", "_id").StringValue() != "main" || !update.Lookup("upsert").Boolean() || set.Lookup("workspaceGroupId").StringValue() != "w" || !set.Lookup("approvalRequired").Boolean() || set.Lookup("pendingMembers").AsInt64() != 1 || set.Lookup("acceptedMembers").AsInt64() != 2 {
					t.Fatal(update)
				}
			}
		})
	}
}

func TestParticipantOverlayUpdates(t *testing.T) {
	ok, none := testdb.Written(1), eventRows()
	source := bson.M{"sourceId": "e", "status": "A", "mode": "mingle", "startAtIso": "2027-01-02T10:00", "topics": bson.A{"topic"}, "admins": bson.A{"a"}}
	old := bson.M{"_id": "m", "approvalRequired": false, "ticketing": true}
	overlayFields(old, source, bson.M{"syncKey": "k", "createdUser": "u"}, "u", 2, 1, "now")
	if old["endAtIso"] != source["startAtIso"] || old["mode"] != "Mingle" {
		t.Fatal(old)
	}
	for _, tc := range []struct {
		name    string
		edit    func(bson.M)
		changed bool
	}{
		{"unchanged", func(bson.M) {}, false},
		{"counts", func(d bson.M) { d["acceptedMembers"] = 1 }, true},
		{"topics", func(d bson.M) { d["topics"] = bson.A{"other"} }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := maps.Clone(old)
			tc.edit(original)
			db := testdb.Offline(t, eventRows(original), ok)
			err := reconcileOverlay(t.Context(), db.DB, source, "u", true, 2, 1, "later")
			if err != nil || (len(db.Commands) == 2) != tc.changed {
				t.Fatal(err, len(db.Commands))
			}
		})
	}
	suppressed := eventRows(bson.M{"status": "T", "statusBeforeSuppression": "A"})
	for _, tc := range []struct {
		name    string
		source  bson.M
		steps   []bson.D
		minimal bool
	}{
		{"suppressed", source, []bson.D{suppressed, ok}, true},
		{"trashed", bson.M{"status": "T", "updatedDate": "then"}, []bson.D{suppressed, ok}, false},
		{"plain trash", bson.M{"status": "T"}, []bson.D{eventRows(bson.M{"status": "T"}), ok}, false},
		{"draft", bson.M{"status": "DR", "creatorUserId": "c", "endAtIso": "later"}, []bson.D{eventRows(bson.M{}), none, ok}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			if err := reconcileOverlay(t.Context(), db.DB, tc.source, "u", false, 0, 0, "later"); err != nil || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
			set := db.Commands[len(db.Commands)-1].Lookup("updates", "0", "u", "$set").Document()
			if (set.Lookup("status").Type == 0) != tc.minimal || tc.name == "trashed" && set.Lookup("trashedAtIso").StringValue() != "then" {
				t.Fatal(set)
			}
		})
	}
}
