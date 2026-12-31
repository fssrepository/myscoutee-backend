package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func eventWork(failure string) EventLifecycleWork {
	call := func(name string) error {
		if name == failure {
			return errors.New(name)
		}
		return nil
	}
	return EventLifecycleWork{
		Project: func(context.Context, *mongo.Database, string, string, int64, bool, string) error {
			return call("project")
		},
		Reminders: func(context.Context, *mongo.Database, bson.M, string) error { return call("reminders") },
		Schedule:  func(context.Context, *mongo.Database, string, bson.M) error { return call("schedule") },
		Enqueue:   func(context.Context, *mongo.Database, string, string) error { return call("enqueue") },
		Refresh:   func(context.Context, *mongo.Database, string) error { return call("refresh") },
	}
}
func lifecycleAction(status string) *EventAction {
	return &EventAction{Event: bson.M{"_id": "id", "sourceId": "e", "creatorUserId": "u", "status": status}, Before: bson.M{"admins": []string{"u"}, "acceptedMemberUserIds": []string{"u", "v"}}, Admin: true, ID: "e", Actor: "u"}
}
func TestEventWorkDelivery(t *testing.T) {
	ctx := t.Context()
	fail, ok := testdb.Failure(), testdb.Written(1)
	if err := EnsureLifecycleIndex(ctx, testdb.Offline(t, ok, ok).DB); err != nil {
		t.Fatal(err)
	}
	ordinary := bson.M{"id": "op", "notificationReason": "modified"}
	profile := func(raw any) bson.M { return bson.M{"id": "key", "profileStatus": true, "notification": raw} }
	intent := bson.M{"type": "updated", "recipientUserIds": bson.A{"v"}}
	for _, tc := range []struct {
		name  string
		work  bson.M
		steps []bson.D
		fail  bool
	}{
		{"missing", nil, nil, true}, {"deferred", profile(nil), nil, false}, {"project", ordinary, nil, true}, {"schedule", ordinary, nil, true}, {"enqueue", ordinary, nil, true}, {"refresh", ordinary, nil, true},
		{"encode", profile(make(chan int)), nil, true}, {"decode", profile(bson.M{"type": bson.M{}}), nil, true}, {"notification", profile(intent), []bson.D{fail}, true},
		{"profile", profile(bson.M{}), []bson.D{ok}, false}, {"quiet", profile(nil), []bson.D{ok}, false},
		{"complete", bson.M{"id": "op"}, []bson.D{fail}, true}, {"success", ordinary, []bson.D{ok}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			w := eventWork(tc.name)
			if tc.name != "deferred" {
				w.Outbox = &jobs.Outbox{DB: db.DB, Routing: eventRouting(false)}
			}
			recovery := w.Recovery()
			err := recovery.Deliver(ctx, db.DB, bson.M{"sourceId": "e", "lifecycleWork": bson.A{tc.work}})
			if recovery.Collection != "events" || (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
			if tc.name == "success" && db.Commands[0].Lookup("updates", "0", "u", "$pull", "lifecycleWork", "id").StringValue() != "op" {
				t.Fatal(db.Commands)
			}
		})
	}
}
func TestPersistEventWork(t *testing.T) {
	ctx := t.Context()
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	row := eventRows(lifecycleAction("A").Event)
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		status int
	}{
		{"lookup", []bson.D{fail}, 503}, {"no primary", []bson.D{none}, 409}, {"no change", []bson.D{row}, 409},
		{"full", []bson.D{eventRows(bson.M{"_id": "id", "lifecycleWork": make(bson.A, 32)})}, 503},
		{"write", []bson.D{row, fail}, 503}, {"conflict", []bson.D{row, testdb.Written(0)}, 409}, {"enqueue", []bson.D{row, ok}, 503},
		{"primary", []bson.D{row, ok, fail}, 503}, {"reminders", []bson.D{row, ok, row}, 503}, {"delivery", []bson.D{row, ok, eventRows(bson.M{"lifecycleWork": bson.A{nil}})}, 503},
		{"refresh", []bson.D{row, ok, row}, 503}, {"success", []bson.D{eventRows(bson.M{"_id": "alt"}, bson.M{"_id": "id", "version": 2}), testdb.Written(2), row}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			code := lifecycleAction("A").saveLifecycle(ctx, db.DB, eventWork(tc.name), lifecyclePlan{silent: tc.name == "enqueue"}, func(bson.M, string) bson.M {
				if tc.name == "no change" {
					return nil
				}
				return bson.M{"status": "T"}
			})
			if code != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(code, len(db.Commands))
			}
			if tc.name == "success" {
				cmd := db.Commands[1]
				if cmd.Lookup("updates", "0", "u", "$set", "lifecycleWork").Type != 0 || cmd.Lookup("updates", "1", "u", "$set", "lifecycleWork", "0", "revision").AsInt64() != 3 || cmd.Lookup("updates", "1", "u", "$set", "admins", "0").StringValue() != "u" {
					t.Fatal(cmd)
				}
			}
		})
	}
}
func lifecycleAllowed(tail ...bson.D) []bson.D { return append(eventPermission(true), tail...) }
func TestEventRestore(t *testing.T) {
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	row := eventRows(lifecycleAction("T").Event)
	restored := func(members bson.D) []bson.D { return lifecycleAllowed(row, ok, row, row, none, members) }
	for _, tc := range []struct {
		name   string
		admin  bool
		state  string
		steps  []bson.D
		status int
		want   string
	}{
		{"member error", false, "T", []bson.D{fail}, 503, ""}, {"unavailable", false, "T", []bson.D{none, none, none, none}, 200, "restore-unavailable"},
		{"policy", true, "T", []bson.D{fail}, 503, ""}, {"forbidden", true, "T", append(eventPermission(false), none, none, none), 200, "forbidden"},
		{"save", true, "T", lifecycleAllowed(fail), 503, ""}, {"event", false, "T", []bson.D{none, fail}, 503, ""}, {"snapshot", false, "T", []bson.D{none, none, fail}, 503, ""},
		{"unchanged", true, "A", restored(none), 200, "already-applied"}, {"overlay", true, "A", restored(none), 200, "restored"},
		{"accepted", true, "T", restored(mingleMembers("u")), 200, "accepted"}, {"pending", true, "T", restored(eventRows(replacementMember("u", "pending", "Member"))), 200, "pending"},
		{"invited", true, "T", restored(eventRows(replacementMember("u", "I", "Member"))), 200, "invited"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := lifecycleAction(tc.state)
			a.Admin = tc.admin
			a.Event["isTrashed"] = tc.name == "overlay"
			db := testdb.Offline(t, tc.steps...)
			result, _, code := a.Restore(t.Context(), db.DB, bson.M{"userId": "u"}, eventWork(""))
			if code != tc.status || len(db.Commands) != len(tc.steps) || code == 200 && result["membershipStatus"] != tc.want && result["reason"] != tc.want {
				t.Fatal(code, result, len(db.Commands))
			}
		})
	}
}
func TestTrashOrganizer(t *testing.T) {
	ctx := t.Context()
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	r := resourceFixture()
	r["supplyContributionEntriesByAssetId"] = bson.M{"x": bson.A{bson.M{"userId": "w"}}}
	if ids, err := lifecycleAction("A").lifecycleAudience(ctx, testdb.Offline(t, eventRows(r)).DB, false); err != nil || !slices.Equal(ids, []string{"v", "w"}) {
		t.Fatal(ids, err)
	}
	row := eventRows(lifecycleAction("A").Event)
	trash := eventRows(bson.M{"_id": "id", "status": "T", "cancelledAtIso": "then"})
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		status int
	}{
		{"permission", []bson.D{fail}, 503}, {"member", lifecycleAllowed(fail), 503}, {"forbidden", append(eventPermission(false), none, none, none), 200},
		{"cancel", lifecycleAllowed(), 409}, {"audience", lifecycleAllowed(fail), 503}, {"save", lifecycleAllowed(none, fail), 503},
		{"result", lifecycleAllowed(none, row, ok, row, fail), 503}, {"demo", lifecycleAllowed(none, row, ok, row, none, none, none), 200},
		{"replay", lifecycleAllowed(none, trash, ok, trash, none, none, none), 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			a := lifecycleAction("A")
			a.Admin = tc.name != "member"
			if tc.name == "replay" {
				a.Event["status"] = "T"
			}
			result, code := a.TrashAsOrganizer(ctx, db.DB, bson.M{"userId": "u"}, tc.name == "demo", eventWork(""), func() int {
				if tc.name == "cancel" {
					return 409
				}
				return 200
			})
			if code != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(code, result, len(db.Commands))
			}
			if tc.name == "demo" && db.Commands[6].Lookup("updates", "0", "u", "$set", "cancellationSessionMode").StringValue() != "DEMO" || tc.name == "replay" && db.Commands[6].Lookup("updates", "0", "u", "$set", "cancelledAtIso").Type != 0 {
				t.Fatal(db.Commands)
			}
		})
	}
}

func TestEventPublicationWrites(t *testing.T) {
	none, ok, fail := eventRows(), testdb.Written(1), testdb.Failure()
	row := eventRows(lifecycleAction("DR").Event)
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		status int
	}{
		{"unchanged", []bson.D{row, ok}, 200}, {"chat error", []bson.D{fail}, 503}, {"no chat", []bson.D{none, row, ok}, 200},
		{"existing", []bson.D{eventRows(bson.M{}), none, row, ok}, 200}, {"audience", []bson.D{fail}, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := lifecycleAction("DR")
			if tc.name == "audience" {
				a.Before = nil
			}
			db := testdb.Offline(t, tc.steps...)
			if code := a.SavePublication(t.Context(), db.DB, eventWork(""), tc.name != "unchanged"); code != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(code, len(db.Commands))
			}
			if tc.name == "no chat" && db.Commands[2].Lookup("updates", "0", "u", "$set", "lifecycleWork", "0", "audience", "0").StringValue() != "v" {
				t.Fatal(db.Commands)
			}
		})
	}
	for _, stage := range []bson.M{{}, {"tournamentGroupCapacityMin": 2}} {
		if firstTournamentStage(bson.A{stage}) != nil {
			t.Fatal(stage)
		}
	}
	ready := bson.M{"id": "s", "tournamentGroupCapacityMin": 2, "capacityMax": 4}
	if fields := publicationFields(scheduledEvent(ready), "now", true); fields["cancellationRefundsComplete"] != false || ready["stageStatus"] != "RS" {
		t.Fatal(fields)
	}
	done := scheduledStage("s")
	done["stageStatus"] = "F"
	if fields := publicationFields(scheduledEvent(done), "now", false); done["stageStatus"] != "F" || fields["status"] != "A" {
		t.Fatal(fields)
	}
}
func TestEventPublicationTransitions(t *testing.T) {
	ctx := t.Context()
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	user := bson.M{"userId": "u"}
	row := eventRows(lifecycleAction("A").Event)
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		status int
	}{
		{"policy", []bson.D{fail}, 503}, {"denied", eventPermission(false), 403}, {"member", lifecycleAllowed(), 403}, {"audience", lifecycleAllowed(fail), 503},
		{"save", lifecycleAllowed(none, fail), 503}, {"chat", lifecycleAllowed(none, row, ok, row, fail), 503},
		{"changed", lifecycleAllowed(none, row, ok, row, ok, none, row, none, none), 200},
		{"unchanged", lifecycleAllowed(row, ok, none, row, none, none), 200},
	} {
		t.Run("unpublish "+tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			a := lifecycleAction("A")
			a.Admin = tc.name != "member"
			if tc.name == "unchanged" {
				a.Event["status"] = "DR"
			}
			r, code := a.Unpublish(ctx, db.DB, user, eventWork(""))
			if code != tc.status || len(db.Commands) != len(tc.steps) || code == 200 && r["changed"] != (tc.name == "changed") {
				t.Fatal(r, code, len(db.Commands))
			}
		})
	}
	for i, steps := range [][]bson.D{{fail}, {none}, {none, fail}, {none, row, fail}} {
		w := eventWork("")
		if i == 1 {
			w = eventWork("refresh")
		}
		if _, code := lifecycleAction("A").PublicationResult(ctx, testdb.Offline(t, steps...).DB, w, "publish", true); code != 503 {
			t.Fatal(i, code)
		}
	}
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		status int
	}{
		{"policy", []bson.D{fail}, 503}, {"denied", eventPermission(false), 403}, {"member", lifecycleAllowed(), 403}, {"fresh", lifecycleAllowed(), 200},
		{"cancelled", lifecycleAllowed(fail), 503}, {"refunds", lifecycleAllowed(row, none, none), 200}, {"cleanup", lifecycleAllowed(fail), 503}, {"reopen", lifecycleAllowed(none), 200},
	} {
		t.Run("publish "+tc.name, func(t *testing.T) {
			a := lifecycleAction("DR")
			a.Admin = tc.name != "member"
			if tc.name != "fresh" {
				a.Event["cancelledAtIso"] = "then"
			}
			if tc.name == "cancelled" {
				a.Event["status"] = "A"
			}
			a.Event["cancellationRefundsComplete"] = tc.name != "refunds"
			db := testdb.Offline(t, tc.steps...)
			r, code := a.PreparePublication(ctx, db.DB, user, ReopeningEffects{})
			if code != tc.status || len(db.Commands) != len(tc.steps) || tc.name == "refunds" && r["reason"] != "event-cancellation-pending" {
				t.Fatal(r, code, len(db.Commands))
			}
		})
	}
}
func TestEventTakeOver(t *testing.T) {
	review := func(status string) bson.M {
		return bson.M{"_id": status, "status": "UR", "statusBeforeSuppression": status, "creatorUserId": "c"}
	}
	rows := eventRows(review("DR"), review("T"), review("id"), bson.M{"_id": "active", "status": "A"})
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		status int
	}{
		{"policy", []bson.D{testdb.Failure()}, 503}, {"denied", eventPermission(false), 403}, {"member", lifecycleAllowed(), 200},
		{"review", lifecycleAllowed(rows, testdb.Written(3), eventRows(lifecycleAction("A").Event)), 200},
	} {
		a := lifecycleAction("UR")
		a.Admin = tc.name != "member"
		db := testdb.Offline(t, tc.steps...)
		if code := a.TakeOver(t.Context(), db.DB, bson.M{"userId": "u"}, eventWork("")); code != tc.status || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.name, code, len(db.Commands))
		}
		if tc.name == "review" && (db.Commands[5].Lookup("updates", "0", "u", "$set", "status").StringValue() != "DR" || db.Commands[5].Lookup("updates", "1", "u", "$set", "status").StringValue() != "T" || db.Commands[5].Lookup("updates", "2", "u", "$set", "status").StringValue() != "A") {
			t.Fatal(db.Commands)
		}
	}
}

func TestRestoreMemberLifecycle(t *testing.T) {
	a := lifecycleAction("T")
	a.Admin = false
	none, ok := eventRows(), testdb.Written(1)
	db := testdb.Offline(t, eventRows(suppressedMember("e", "pending")), eventRows(participantEvent("e", "c", "A")), ok, none, none, none, ok, none, none, eventRows(replacementMember("u", "pending", "Member")))
	r, approval, code := a.Restore(t.Context(), db.DB, bson.M{"userId": "u"}, eventWork(""))
	if code != 200 || approval != nil || r["changed"] != true || r["membershipStatus"] != "pending" || r["reason"] != nil {
		t.Fatal(r, approval, code)
	}
}
