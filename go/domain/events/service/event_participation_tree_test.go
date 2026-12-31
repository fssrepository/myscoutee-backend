package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func participationMember(owner, status string) bson.M {
	return bson.M{"_id": owner, "userId": "u", "ownerId": owner, "ownerType": "event", "status": status, "role": "Member"}
}
func suppressedMember(owner, before string) bson.M {
	r := participationMember(owner, "suppressed")
	r["statusBeforeSuppression"] = before
	r["suppressionRootOwnerId"] = "e"
	return r
}
func participantEvent(id, uid, status string) bson.M {
	return bson.M{"_id": id + "-" + uid, "sourceId": id, "ownerUserId": uid, "creatorUserId": "c", "status": status}
}
func TestLeaveSuccessors(t *testing.T) {
	ctx := t.Context()
	admin := func(uid, at string) bson.M {
		return bson.M{"userId": uid, "status": "accepted", "role": "Admin", "actionAtIso": at}
	}
	const t1 = "2026-01-01T10:00:00Z"
	const t2 = "2026-01-01T11:00:00Z"
	choices := eventRows(bson.M{"status": "pending"}, replacementMember("n", "accepted", "Member"), admin("", t1), admin("z", t2), admin("b", t1), admin("a", t1), admin("x", t1), admin("c", t2))
	current := admin("u", t1)
	for _, tc := range []struct {
		creator string
		steps   []bson.D
		want    string
		allowed bool
	}{
		{"u", []bson.D{choices}, "a", true}, {"u", []bson.D{eventRows()}, "", false}, {"c", []bson.D{eventRows()}, "", true}, {"", []bson.D{choices}, "", true}, {"", []bson.D{eventRows()}, "", false},
	} {
		uid, allowed, err := leaveSuccessor(ctx, testdb.Offline(t, tc.steps...).DB, bson.M{"creatorUserId": tc.creator}, current, "u")
		if uid != tc.want || allowed != tc.allowed || err != nil {
			t.Fatal(tc, uid, allowed, err)
		}
	}
}
func TestTransferParticipation(t *testing.T) {
	ctx := t.Context()
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	source := participantEvent("e", "u", "A")
	source["creatorUserId"] = "u"
	source["admins"] = bson.A{"u", "x"}
	docs := eventRows(participantEvent("e", "v", "A"), bson.M{"_id": "other", "ownerUserId": "u", "creatorUserId": "other"}, source)
	single := eventRows(source)
	for _, tc := range []struct {
		name  string
		steps []bson.D
		fail  bool
	}{
		{"events", []bson.D{fail}, true}, {"none", []bson.D{none}, false}, {"profile", []bson.D{single, fail}, true},
		{"write", []bson.D{single, none, fail}, true}, {"missing", []bson.D{single, none, ok, none}, false},
		{"man", []bson.D{single, eventRows(bson.M{"gender": "man"}), ok, none}, false},
		{"merge", []bson.D{docs, eventRows(bson.M{"name": "Next", "gender": "woman"}), ok, testdb.Written(2), none}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			err := transferEventOwnership(ctx, db.DB, "e", "u", "v", "now")
			if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
			if tc.name == "merge" && (db.Commands[2].Lookup("deletes", "0", "q", "ownerUserId").StringValue() != "v" || db.Commands[3].Lookup("updates", "1", "u", "$set", "creatorName").StringValue() != "Next" || db.Commands[3].Lookup("updates", "1", "u", "$set", "admins", "0").StringValue() != "x") {
				t.Fatal(db.Commands)
			}
		})
	}
}
func TestTrashParticipation(t *testing.T) {
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	own := participantEvent("e", "u", "T")
	child := participantEvent("child", "c", "A")
	saved := participantEvent("e", "u", "T")
	saved["statusBeforeSuppression"] = "A"
	for _, tc := range []struct {
		name          string
		steps         []bson.D
		changed, fail bool
	}{
		{"lookup", []bson.D{fail}, false, true}, {"absent", []bson.D{none}, false, false},
		{"saved", []bson.D{eventRows(child, participantEvent("e", "other", "A"), participantEvent("e", "u", "A"), own, saved)}, false, false},
		{"missing", []bson.D{eventRows(own, child), ok, ok}, true, false}, {"write", []bson.D{eventRows(child), fail}, false, true},
	} {
		db := testdb.Offline(t, tc.steps...)
		changed, err := trashParticipation(t.Context(), db.DB, []string{"e", "child"}, "e", "u", "now", true)
		if changed != tc.changed || (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.name, changed, err, len(db.Commands))
		}
		if changed && db.Commands[2].Lookup("documents", "0", "statusBeforeSuppression").StringValue() != "A" {
			t.Fatal(db.Commands)
		}
	}
}
func TestRefreshParticipation(t *testing.T) {
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	ctx := t.Context()
	for _, id := range []string{"e", "e:"} {
		if refreshSubEventMembers(ctx, nil, id) != nil {
			t.Fatal(id)
		}
	}
	for i, steps := range [][]bson.D{{fail}, {none, fail}, {none, testdb.Written(0)}, {none, ok, none}} {
		if err := refreshSubEventMembers(ctx, testdb.Offline(t, steps...).DB, "e:s"); (err != nil) != (i < 2) {
			t.Fatal(i, err)
		}
	}
	if root, sub := groupCounterScope("e:mingle-round-1:table:2"); root != "e" || sub != "mingle-round-1" {
		t.Fatal(root, sub)
	}
	if root, _ := groupCounterScope("e:mingle-round-1"); root != "" {
		t.Fatal(root)
	}
	sub := bson.M{"ownerType": "subEvent", "ownerId": "e:s", "status": "accepted"}
	group := bson.M{"ownerType": "group", "ownerId": "e:s:group:1", "status": "suppressed", "statusBeforeSuppression": "accepted"}
	tree := []bson.M{sub, group, group, {"ownerType": "group", "ownerId": "legacy", "status": "pending"}, {"ownerType": "group", "ownerId": "e::group:2", "status": "pending"}, {"ownerType": "group"}, {"ownerType": "group", "ownerId": "g", "status": "suppressed", "statusBeforeSuppression": "pending"}, {"ownerType": "event"}}
	if rooms := acceptedChildRooms(tree); len(rooms) != 3 || rooms[1].ID != "e:s:group:1" {
		t.Fatal(rooms)
	}
	for i, steps := range [][]bson.D{{fail}, {none, fail}, {none, none, none, ok, fail}, {none, none, none, ok, none, testdb.Written(0), fail}, {none, none, none, ok, none, testdb.Written(0), none, none, none}} {
		db := testdb.Offline(t, steps...)
		if err := refreshParticipationTree(ctx, db.DB, []string{"e"}, "u", tree); (err == nil) != (i == 4) || len(db.Commands) != len(steps) {
			t.Fatal(i, err, len(db.Commands))
		}
	}
}
func TestRetireParticipation(t *testing.T) {
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	users := mingleMembers("u")
	tree := eventRows(participationMember("e", "accepted"), bson.M{"ownerType": "group", "ownerId": "legacy", "status": "pending"})
	prefix := func(tail ...bson.D) []bson.D { return append([]bson.D{users, tree, ok, none, none, ok}, tail...) }
	for _, tc := range []struct {
		name  string
		steps []bson.D
		fail  bool
	}{
		{"roots", []bson.D{fail}, true}, {"none", []bson.D{none}, false}, {"tree", []bson.D{users, fail}, true},
		{"delete", []bson.D{users, tree, fail}, true}, {"cleanup", []bson.D{users, tree, ok}, true}, {"refresh", []bson.D{users, tree, ok, fail}, true},
		{"reservations", prefix(), true}, {"reconcile", prefix(fail), true}, {"counters", prefix(none), true}, {"members", prefix(none), true}, {"complete", prefix(none), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			call := func(name string) error {
				calls = append(calls, name)
				if name == tc.name {
					return errors.New(name)
				}
				return nil
			}
			effects := ReopeningEffects{Cleanup: func(ids []string, stamp string) error {
				if !slices.Equal(ids, []string{"u"}) || stamp == "" {
					t.Fatal(ids, stamp)
				}
				return call("cleanup")
			},
				Reservations:   func(context.Context, *mongo.Database, string, []string) error { return call("reservations") },
				Counters:       func(context.Context, *mongo.Database, []string) error { return call("counters") },
				MembersChanged: func(context.Context, *mongo.Database, string, string) error { return call("members") }}
			db := testdb.Offline(t, tc.steps...)
			err := (&EventAction{ID: "e", Actor: "c"}).RetireCancelledParticipation(t.Context(), db.DB, effects)
			if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) || tc.name == "complete" && !slices.Equal(calls, []string{"cleanup", "reservations", "counters", "members"}) {
				t.Fatal(err, len(db.Commands), calls)
			}
		})
	}
}

func TestSuppressParticipation(t *testing.T) {
	ctx := t.Context()
	none, fail, ok, miss := eventRows(), testdb.Failure(), testdb.Written(1), testdb.Written(0)
	user := bson.M{"userId": "u"}
	if _, code := SuppressEventParticipation(ctx, nil, user, "", nil, nil); code != 400 {
		t.Fatal(code)
	}
	if _, code := SuppressEventParticipation(ctx, nil, nil, "e", nil, nil); code != 400 {
		t.Fatal(code)
	}
	event := eventRows(participantEvent("e", "c", "A"))
	own := bson.M{"creatorUserId": "u", "ownerUserId": "u", "sourceId": "e"}
	host := eventRows(own)
	current := participationMember("e", "accepted")
	member := eventRows(current)
	successor := eventRows(replacementMember("v", "accepted", "Admin"))
	pending := func(kind string) bson.D {
		row := participationMember("e", "pending")
		row["requestKind"] = kind
		return eventRows(row)
	}
	repaired := eventRows(suppressedMember("e", "accepted"), participationMember("other", "accepted"), suppressedMember("e:child", "removed"))
	invalid := suppressedMember("e", "accepted")
	invalid["suppressionRootOwnerId"] = "other"
	missing := eventRows(bson.M{"ownerType": "group"}, participationMember("other", "accepted"))
	active := func(more ...bson.D) []bson.D {
		return append([]bson.D{event, member, none, ok, eventDistinct()}, more...)
	}
	audience := func(more ...bson.D) []bson.D {
		return active(append([]bson.D{none, none, ok, none, none, mingleMembers("v"), mingleMembers("v")}, more...)...)
	}
	leave := func(kind string, more ...bson.D) []bson.D {
		return append([]bson.D{event, pending(kind), none, ok, none, none, none, ok}, more...)
	}
	for _, tc := range []struct {
		name    string
		steps   []bson.D
		status  int
		changed bool
	}{
		{"event", []bson.D{fail}, 503, false}, {"absent", []bson.D{none}, 403, false}, {"workspace", []bson.D{eventRows(bson.M{"workspaceGroupId": "different"})}, 403, false},
		{"tree", []bson.D{event, fail}, 503, false}, {"missing", []bson.D{event, missing}, 200, false}, {"different root", []bson.D{event, eventRows(invalid)}, 200, false}, {"invalid state", []bson.D{event, eventRows(suppressedMember("e", "removed"))}, 200, false},
		{"successor", []bson.D{host, member, fail}, 503, false}, {"last admin", []bson.D{host, member, none}, 200, false},
		{"transfer", []bson.D{host, member, successor, fail}, 503, false}, {"reload", []bson.D{host, member, successor, none, fail}, 503, false},
		{"trash", []bson.D{host, member, successor, none, event, fail}, 503, false}, {"states", []bson.D{event, member, none, fail}, 503, false},
		{"concurrent", []bson.D{event, member, none, miss}, 503, false}, {"tournament", []bson.D{event, member, none, ok, fail}, 503, false},
		{"cleanup", active(), 503, false}, {"waitlist", active(fail), 503, false}, {"audience", active(none, none, ok, none, fail), 503, false},
		{"name", audience(fail), 503, false}, {"notify", audience(none), 503, false}, {"refresh", audience(none, fail), 503, false},
		{"accepted", audience(none, none, none, none, ok), 200, true},
		{"repair refresh", []bson.D{event, repaired, none, fail}, 503, false},
		{"repair", []bson.D{event, eventRows(suppressedMember("e", "accepted"), invalid), none, none, none, none, ok, none, none, ok, none, none, none, none}, 200, false},
		{"saved repair", []bson.D{event, eventRows(suppressedMember("e", "pending")), event, ok, none, none, none, ok}, 200, true},
		{"reject", leave("invite", fail), 503, false}, {"inbox", leave("invite", ok, fail), 503, false}, {"invitation", leave("invite", ok, miss), 200, true},
		{"cancel notice", leave("join"), 503, false}, {"cancel", leave("join"), 200, true}, {"payment", leave("payment"), 200, true},
		{"child", []bson.D{event, eventRows(bson.M{"ownerType": "group", "ownerId": "g", "status": "accepted"}, participationMember("e", "I"), participationMember("stale", "removed")), none, testdb.Written(2), none, none, none, ok}, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			d := &eventDelivery{fail: tc.name == "notify" || tc.name == "cancel notice"}
			result, code := SuppressEventParticipation(ctx, db.DB, user, "e", d, func(now string) (map[string]string, error) {
				if tc.name == "cleanup" {
					return nil, errors.New("cleanup")
				}
				return map[string]string{"car": "v"}, nil
			})
			if code != tc.status || len(db.Commands) != len(tc.steps) || (result != nil && result.Applied) != tc.changed {
				t.Fatal(code, result, len(db.Commands), len(tc.steps))
			}
			if tc.name == "accepted" && (!result.Announce || result.Name != "u" || len(d.intents) == 0) || tc.name == "repair" && (result == nil || !result.Repair || result.Announce || len(d.intents) != 0) || tc.name == "child" && len(result.ChildRooms) != 1 {
				t.Fatal(result, d)
			}
		})
	}
}
func TestRestoreParticipation(t *testing.T) {
	none, fail, ok, miss := eventRows(), testdb.Failure(), testdb.Written(1), testdb.Written(0)
	canonical := participantEvent("e", "c", "A")
	canonical["capacityTotal"] = 2
	overlay := participantEvent("e", "u", "T")
	overlay["statusBeforeSuppression"] = "A"
	trash := participantEvent("e", "u", "T")
	docs := eventRows(canonical, overlay)
	source := eventRows(canonical)
	root := suppressedMember("e", "accepted")
	tree := eventRows(root)
	pending := eventRows(suppressedMember("e", "pending"))
	legacy := participationMember("e", "deleted")
	legacy["updatedUser"] = "u"
	wrong := suppressedMember("e", "accepted")
	wrong["suppressionRootOwnerId"] = "other"
	invite := participationMember("e", "pending")
	invite["requestKind"] = "invite"
	slot := suppressedMember("e:slot:x", "accepted")
	child := participantEvent("e:slot:x", "c", "A")
	child["capacityTotal"] = 1
	group := suppressedMember("g", "accepted")
	group["ownerType"] = "group"
	others := eventRows(root, slot)
	full := mingleMembers("v", "w")
	own := eventRows(root, replacementMember("v", "accepted", "Member"))
	refresh := []bson.D{none, none, none, ok}
	finish := func(head ...bson.D) []bson.D { return append(append(head, refresh...), none, none) }
	for _, tc := range []struct {
		name              string
		steps             []bson.D
		status            int
		changed, approved bool
	}{
		{"tree", []bson.D{fail}, 503, false, false}, {"no root", []bson.D{eventRows(slot, group)}, 200, false, false}, {"events", []bson.D{tree, fail}, 503, false, false},
		{"no canonical", []bson.D{tree, eventRows(bson.M{"sourceId": "e"}, trash)}, 200, false, false},
		{"trashed", []bson.D{tree, eventRows(participantEvent("e", "c", "T"))}, 200, false, false},
		{"workspace", []bson.D{tree, eventRows(bson.M{"sourceId": "e", "ownerUserId": "c", "creatorUserId": "c", "workspaceGroupId": "other"})}, 200, false, false},
		{"wrong root", []bson.D{eventRows(wrong), docs}, 200, false, false}, {"bad state", []bson.D{eventRows(suppressedMember("e", "removed")), docs}, 200, false, false},
		{"other removal", []bson.D{eventRows(participationMember("e", "deleted")), docs}, 200, false, false},
		{"marked removal", []bson.D{eventRows(suppressedMember("e", "accepted"), bson.M{"ownerType": "event", "ownerId": "e", "status": "deleted", "suppressionRootOwnerId": "other"}), docs}, 200, false, false},
		{"not invited", []bson.D{eventRows(participationMember("e", "pending")), docs}, 200, false, false},
		{"capacity read", []bson.D{tree, source, fail}, 503, false, false}, {"capacity", []bson.D{tree, source, full}, 200, false, false},
		{"slot absent", []bson.D{others, eventRows(canonical, participantEvent("e:slot:x", "u", "A")), none}, 200, false, false},
		{"slot trashed", []bson.D{others, eventRows(canonical, participantEvent("e:slot:x", "c", "T")), none}, 200, false, false},
		{"slot workspace", []bson.D{others, eventRows(canonical, bson.M{"sourceId": "e:slot:x", "creatorUserId": "c", "ownerUserId": "c", "workspaceGroupId": "other"}), none}, 200, false, false},
		{"slot full", []bson.D{others, eventRows(canonical, child), none, full}, 200, false, false},
		{"overlay write", []bson.D{tree, docs, own, fail}, 503, false, false}, {"overlay conflict", []bson.D{tree, docs, own, miss}, 503, false, false},
		{"membership", []bson.D{tree, docs, own, ok, fail}, 503, false, false}, {"refresh", []bson.D{pending, source, ok, fail}, 503, false, false},
		{"pending", append([]bson.D{pending, source, ok}, refresh...), 200, true, false},
		{"invitation", append([]bson.D{eventRows(invite), eventRows(canonical, trash), ok}, refresh...), 200, true, false},
		{"invited", append([]bson.D{eventRows(participationMember("e", "I")), docs, ok}, refresh...), 200, true, false},
		{"legacy", finish(eventRows(legacy), eventRows(canonical, trash), own, ok), 200, true, true},
		{"accepted", finish(tree, docs, own, ok, ok), 200, true, true},
		{"children", finish(eventRows(root, slot, group, participationMember("irrelevant", "removed")), eventRows(canonical, participantEvent("e", "u", "A")), own, testdb.Written(3)), 200, true, true},
		{"two events", append(append([]bson.D{others, eventRows(canonical, child), own, none, testdb.Written(2)}, refresh...), none, none, none, ok, none, none), 200, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			changed, approved, code := (&EventAction{ID: "e", Actor: "u"}).RestoreParticipation(t.Context(), db.DB)
			if changed != tc.changed || (approved != nil) != tc.approved || code != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(changed, approved, code, len(db.Commands), len(tc.steps))
			}
			if tc.approved && !slices.Contains(approved.Accepted, "u") {
				t.Fatal(approved)
			}
		})
	}
	if restoreEventStatus("DR") != "DR" || restoreEventStatus("B") != "A" {
		t.Fatal("restore status")
	}
}

func TestRestoreIgnoresUnusableSlotCopies(t *testing.T) {
	none, ok := eventRows(), testdb.Written(1)
	root := suppressedMember("e", "pending")
	child := suppressedMember("e:slot:x", "pending")
	for _, slot := range []bson.M{participantEvent("e:slot:x", "u", "T"), participantEvent("e:slot:x", "c", "T")} {
		db := testdb.Offline(t, eventRows(root, child), eventRows(participantEvent("e", "c", "A"), slot), testdb.Written(2), none, none, none, ok, none, none, none, ok)
		changed, approval, code := (&EventAction{ID: "e", Actor: "u"}).RestoreParticipation(t.Context(), db.DB)
		if code != 200 || !changed || approval != nil || len(db.Commands) != 11 {
			t.Fatal(changed, approval, code, len(db.Commands))
		}
	}
}
