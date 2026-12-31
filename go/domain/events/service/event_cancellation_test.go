package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestCancellationTasks(t *testing.T) {
	ctx := t.Context()
	ok, none, fail := testdb.Written(1), eventRows(), testdb.Failure()
	e := bson.M{"sourceId": "e", "cancelledAtIso": "then", "paidTermsChangedAtIso": "today"}
	row := eventRows(e)
	for _, tc := range []struct {
		steps []bson.D
		fail  bool
	}{{nil, true}, {[]bson.D{fail}, true}, {[]bson.D{row, row}, false}} {
		db := testdb.Offline(t, tc.steps...)
		a, b, err := CancellationEvents(ctx, db.DB, nil, eventRouting(tc.steps == nil))
		if (err != nil) != tc.fail || err == nil && (len(a) != 1 || len(b) != 1) {
			t.Fatal(a, b, err)
		}
	}
	d := new(eventDelivery)
	for _, kind := range []string{"event-booking-cancelled", "event-cancelled"} {
		if err := NotifyCancellation(ctx, d, "e", "title", []string{"a", "b", "a"}, kind, "v1", "a"); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(d.intents[0].RecipientUserIDs, []string{"a", "b"}) || !slices.Equal(d.intents[1].RecipientUserIDs, []string{"b"}) || d.operations[1] != "event-cancelled:e:v1" {
		t.Fatal(d)
	}
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		failed bool
	}{
		{"notify", []bson.D{fail}, true}, {"pending", nil, false}, {"reconcile", []bson.D{fail}, true}, {"complete", []bson.D{none, ok}, false},
		{"terms eligibility", []bson.D{fail}, true}, {"terms notify", []bson.D{ok, fail}, true}, {"terms complete", []bson.D{ok, ok}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			box := jobs.Outbox{DB: db.DB}
			var ids []string
			if strings.Contains(tc.name, "notify") {
				ids = []string{"u"}
				e["title"] = "event"
			} else {
				delete(e, "title")
			}
			var err error
			if strings.HasPrefix(tc.name, "terms") {
				err = FinishChangedTerms(ctx, box, e, ids)
			} else {
				err = FinishCancellation(ctx, box, e, ids, tc.name != "pending")
			}
			if (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
			if tc.name == "complete" && db.Commands[1].Lookup("updates", "0", "q", "cancelledAtIso").StringValue() != "then" {
				t.Fatal(db.Commands)
			}
			if tc.name == "terms complete" && db.Commands[1].Lookup("updates", "0", "q", "paidTermsChangedAtIso").StringValue() != "today" {
				t.Fatal(db.Commands)
			}
		})
	}
}

func TestPrepareEventAction(t *testing.T) {
	fail, none := testdb.Failure(), eventRows()
	u := bson.M{"userId": "u"}
	e := eventRows(bson.M{"sourceId": "e", "creatorUserId": "u"})
	for _, tc := range []struct {
		user               bson.M
		id                 string
		steps              []bson.D
		fail, ready, admin bool
	}{
		{nil, "e", nil, false, false, false}, {u, "", nil, false, false, false},
		{u, "e", []bson.D{fail}, true, false, false}, {u, "e", []bson.D{none}, false, false, false},
		{u, "e", []bson.D{eventRows(bson.M{"workspaceGroupId": "different"})}, false, false, false},
		{u, "e", []bson.D{e, fail}, true, false, false}, {u, "e", []bson.D{e, e, none}, false, true, true},
		{u, "e", []bson.D{eventRows(bson.M{"sourceId": "e"}), none, none}, false, true, false},
	} {
		db := testdb.Offline(t, tc.steps...)
		action, err := PrepareEventAction(t.Context(), db.DB, tc.user, tc.id)
		if (err != nil) != tc.fail || (action != nil) != tc.ready || action != nil && action.Admin != tc.admin {
			t.Fatal(tc, action, err)
		}
	}
}

func TestOrganizerCancellation(t *testing.T) {
	ok, fail, none := testdb.Written(1), testdb.Failure(), eventRows()
	u := bson.M{"userId": "u"}
	run := func(steps ...bson.D) []bson.D { return append(eventPermission(true), steps...) }
	for _, tc := range []struct {
		name         string
		steps        []bson.D
		failed, done bool
	}{
		{"member", nil, false, false}, {"access", []bson.D{fail}, true, false}, {"denied", eventPermission(false), false, false},
		{"save", run(fail), true, false}, {"archive", run(ok, fail), true, false}, {"enqueue", run(ok, ok), true, false},
		{"suspend", run(ok, ok), true, false}, {"reload", run(ok, ok, fail), true, false}, {"snapshot", run(ok, ok, none, fail), true, false},
		{"cancel", run(ok, ok, none, none, none), false, true}, {"again", run(ok, ok, none, none, none), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			e := bson.M{"sourceId": "e"}
			if tc.name == "again" {
				e["generated"] = true
				e["cancelledAtIso"] = "then"
			}
			a := EventAction{Event: e, ID: "e", Actor: "u", Admin: tc.name != "member"}
			enqueue := func(context.Context, *mongo.Database, string, string) error {
				if tc.name == "enqueue" {
					return errors.New("queue")
				}
				return nil
			}
			suspend := func(context.Context, *mongo.Database, string, string, string) error {
				if tc.name == "again" {
					t.Fatal("generated")
				}
				if tc.name == "suspend" {
					return errors.New("suspend")
				}
				return nil
			}
			r, err := a.CancelAsOrganizer(t.Context(), db.DB, u, tc.name == "again", enqueue, suspend)
			if (err != nil) != tc.failed || (r != nil) != tc.done || len(db.Commands) != len(tc.steps) {
				t.Fatal(r, err, len(db.Commands))
			}
			if tc.done {
				set := db.Commands[4].Lookup("updates", "0", "u", "0", "$set").Document()
				if r["action"] != "cancel" || (r["reason"] == "already-applied") != (tc.name == "again") || set.Lookup("cancelledAtIso", "$cond", "2").StringValue() != "$cancelledAtIso" || set.Lookup("cancellationRefundsComplete", "$cond", "2").StringValue() != "$cancellationRefundsComplete" {
					t.Fatal(r, set)
				}
			}
		})
	}
}

func TestLeaveResult(t *testing.T) {
	fail, none := testdb.Failure(), eventRows()
	for _, tc := range []struct {
		name                  string
		steps                 []bson.D
		changed, cancel, fail bool
		action, reason        string
	}{
		{"slots", []bson.D{fail}, true, false, true, "", ""}, {"event", []bson.D{none, fail}, true, false, true, "", ""}, {"snapshot", []bson.D{none, none, fail}, true, false, true, "", ""},
		{"left", []bson.D{none, none, none, none}, true, false, false, "leave", ""},
		{"cancel", []bson.D{none, none, none, none}, false, true, false, "cancel", ""},
		{"already", []bson.D{none, none, none, none}, false, false, false, "leave", "already-applied"},
		{"blocked", []bson.D{none, none, none}, false, false, false, "leave", "leave-not-allowed"},
	} {
		db := testdb.Offline(t, tc.steps...)
		a := EventAction{ID: "e", Actor: "u"}
		if tc.name == "blocked" || tc.changed {
			a.Before = bson.M{"acceptedMemberUserIds": []string{"u"}}
		}
		result, err := a.LeaveResult(t.Context(), db.DB, "s", "session", tc.changed, tc.cancel)
		if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) || memberText(result, "action") != tc.action || memberText(result, "reason") != tc.reason {
			t.Fatal(tc.name, result, err, len(db.Commands))
		}
	}
}
