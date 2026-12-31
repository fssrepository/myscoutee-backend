package service

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestJoinLosesLastSeat(t *testing.T) {
	none, ok := eventRows(), testdb.Written(1)
	occupied := eventRows(bson.M{"userId": "v", "role": "Member", "status": "accepted"})
	db := testdb.Offline(t, none, occupied, none, ok, none, none, none, ok, none, none, none)
	plan := JoinPlan{Event: bson.M{"sourceId": "e", "capacityTotal": 1}, Kind: "join"}
	outcome, status := plan.Apply(t.Context(), db.DB, bson.M{"userId": "u"}, new(eventDelivery), true, "")
	if status != 200 || outcome.Result["membershipStatus"] != "pending" || outcome.Booking != nil {
		t.Fatal(status, outcome)
	}
	saved := db.Commands[3].Lookup("documents", "0", "requestKind").StringValue()
	if saved != "waitlist" || outcome.Result["pendingReason"] != saved {
		t.Fatalf("saved %v, response reason %v", saved, outcome.Result["pendingReason"])
	}
}

func TestPendingJoinKind(t *testing.T) {
	fail, none, host := testdb.Failure(), eventRows(), eventRows(bson.M{"role": "Admin"})
	payment := bson.M{"status": "pending", "requestKind": "payment"}
	approval := bson.M{"approvalRequired": true}
	invite := func(uid string) bson.M {
		return bson.M{"status": "pending", "requestKind": "invite", "invitedByUserId": uid}
	}
	vip := bson.M{"status": "pending", "eventVipInvitation": true, "eventVipAcceptedAtIso": "then", "invitedByUserId": "c"}
	for _, tc := range []struct {
		name       string
		event, row bson.M
		requested  string
		steps      []bson.D
		want       string
		fail       bool
	}{
		{"waitlist", nil, nil, "waitlist", nil, "waitlist", false}, {"full", bson.M{"full": true}, nil, "", nil, "waitlist", false},
		{"lookup", nil, payment, "", []bson.D{fail}, "payment", true},
		{"live", nil, payment, "", []bson.D{eventRows(bson.M{"expiresAtIso": "2099-01-01T10:00:00Z"})}, "payment", false},
		{"missing", nil, payment, "", []bson.D{none}, "payment", false},
		{"invalid", approval, payment, "", []bson.D{eventRows(bson.M{})}, "approval", false},
		{"expired", nil, payment, "", []bson.D{eventRows(bson.M{"expiresAtIso": "2000-01-01T10:00:00Z"})}, "payment", false},
		{"requested", nil, nil, "approval", nil, "approval", false}, {"required", approval, nil, "", nil, "approval", false},
		{"accepted", approval, bson.M{"status": "accepted"}, "", nil, "join", false},
		{"unknown inviter", approval, invite(""), "", nil, "join", false},
		{"admin", approval, invite("c"), "", []bson.D{host}, "join", false},
		{"known", approval, invite("c"), "", []bson.D{none}, "join", false},
		{"member", nil, invite("m"), "", []bson.D{none}, "approval", false},
		{"host error", nil, invite("m"), "", []bson.D{fail}, "", true},
		{"vip", approval, vip, "", []bson.D{host}, "join", false}, {"former", approval, vip, "", []bson.D{none}, "approval", false},
		{"offered", approval, bson.M{"status": "pending", "eventVipInvitation": true}, "", nil, "approval", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			kind, err := pendingKind(t.Context(), db.DB, tc.event, tc.row, []string{"c"}, "u", tc.requested)
			if (err != nil) != tc.fail || kind != tc.want || len(tc.steps) != len(db.Commands) {
				t.Fatal(kind, err, len(db.Commands))
			}
		})
	}
}

func TestJoinResultAndTransitions(t *testing.T) {
	parent := bson.M{"slotsEnabled": true, "slotTemplates": bson.A{bson.M{}}}
	if !JoinRecordFull(parent) || !JoinRecordFull(bson.M{"capacityTotal": 1, "acceptedMembers": 1}) {
		t.Fatal("full")
	}
	if row := JoinResult(parent, nil, "e", "", "pending", "approval", "", true); row["full"] != true || row["pendingReason"] != "approval" {
		t.Fatal(row)
	}
	if joinAtCapacity(bson.M{"capacityTotal": 1}, []bson.M{{}}, "u") {
		t.Fatal("anonymous")
	}
	for _, tc := range []struct {
		e, m bson.M
		want string
	}{
		{bson.M{"creatorUserId": "u"}, nil, "hosting"}, {nil, bson.M{"admins": []string{"u"}}, "hosting"},
		{bson.M{"status": "T"}, bson.M{"pendingMemberUserIds": []string{"u"}}, "trash"},
		{bson.M{"isTrashed": true}, bson.M{"admins": []string{"u"}}, "trash"},
	} {
		if bucket := eventBucket(tc.e, tc.m, "u"); bucket != tc.want {
			t.Fatal(bucket)
		}
	}
	draft := bson.M{"published": false}
	for _, tc := range []struct {
		before, after bson.M
		delta         int
	}{{draft, nil, -1}, {nil, draft, 1}, {bson.M{"status": "DR"}, nil, -1}, {nil, bson.M{"status": "DR"}, 1}} {
		change := eventActivityTransition(tc.before, tc.after, "hosting", "hosting", false)
		if change["event"].(bson.M)["drafts"] != tc.delta {
			t.Fatal(change)
		}
	}
	if delta := eventActivityTransition(nil, nil, "active", "active", true); delta["event"] != nil || delta["chats"] != 1 {
		t.Fatal(delta)
	}
}

func TestSharedJoin(t *testing.T) {
	user := bson.M{"userId": "u"}
	event := eventRows(bson.M{"sourceId": "e", "creatorUserId": "c"})
	fail, none := testdb.Failure(), eventRows()
	for _, tc := range []struct {
		name   string
		user   bson.M
		steps  []bson.D
		status int
	}{
		{"lookup", user, []bson.D{fail}, 503}, {"missing", user, []bson.D{none}, 403},
		{"workspace", user, []bson.D{eventRows(bson.M{"workspaceGroupId": "different"})}, 403},
		{"record", user, []bson.D{event, fail}, 503}, {"cancelled", user, []bson.D{event, eventRows(bson.M{"cancelledAtIso": "now"})}, 409},
		{"anonymous", nil, []bson.D{event, event}, 403}, {"creator", bson.M{"userId": "c"}, []bson.D{event, event}, 403},
		{"block error", user, []bson.D{event, event, fail}, 503}, {"hidden", user, []bson.D{event, event, event}, 403},
		{"policy", user, []bson.D{event, event, none, fail}, 503},
		{"denied", user, append([]bson.D{event, event, none}, eventPermission(false)...), 403},
		{"already", user, append(append([]bson.D{event, event, none}, eventPermission(true)...), eventRows(bson.M{"status": "accepted"})), 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			if changed, status := RequestSharedJoin(t.Context(), db.DB, tc.user, "e", nil); changed || status != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(changed, status, len(db.Commands))
			}
		})
	}
}

func TestPrepareJoin(t *testing.T) {
	fail, none := testdb.Failure(), eventRows()
	event := eventRows(bson.M{"sourceId": "e", "creatorUserId": "c"})
	u := bson.M{"userId": "u"}
	locked := eventRows(bson.M{"sourceId": "e", "subEvents": bson.A{bson.M{"tournamentLeaderboardType": "score", "stageStatus": "SR"}}})
	allowed := func(e bson.D, steps ...bson.D) []bson.D {
		return append(append([]bson.D{e}, eventPermission(true)...), steps...)
	}
	run := func(steps ...bson.D) []bson.D {
		return append(append([]bson.D{event, none}, eventPermission(true)...), steps...)
	}
	for _, tc := range []struct {
		name   string
		user   bson.M
		steps  []bson.D
		status int
		kind   string
	}{
		{"lookup", u, []bson.D{fail}, 503, ""}, {"none", u, []bson.D{none}, 404, ""}, {"anonymous", nil, []bson.D{event}, 404, ""},
		{"scope", u, []bson.D{eventRows(bson.M{"workspaceGroupId": "different"})}, 403, ""},
		{"cancelled", u, []bson.D{eventRows(bson.M{"cancelledAtIso": "then"})}, 409, ""},
		{"hidden", bson.M{"userId": "u", "blockedUserIds": bson.A{"c"}}, []bson.D{event}, 403, ""},
		{"hidden error", u, []bson.D{event, fail}, 503, ""}, {"policy", u, []bson.D{event, none, fail}, 503, ""},
		{"denied", u, append([]bson.D{event, none}, eventPermission(false)...), 403, ""},
		{"snapshot", u, run(fail), 503, ""}, {"creator", u, allowed(eventRows(bson.M{"creatorUserId": "u"}), none, none), 200, ""},
		{"locked", u, allowed(locked, none, none), 200, ""},
		{"read", u, run(none, none, fail), 503, ""},
		{"kind", u, run(none, none, eventRows(bson.M{"status": "pending", "requestKind": "payment"}), fail), 503, ""},
		{"slot", u, run(none, none, none, fail), 503, ""},
		{"slot scope", u, run(none, none, none, eventRows(bson.M{"generated": true, "workspaceGroupId": "other"})), 403, ""},
		{"slot parent", u, run(none, none, none, eventRows(bson.M{"parentEventId": "other"})), 403, ""},
		{"full", u, run(none, eventRows(bson.M{"userId": "u", "role": "Member", "status": "pending"}), none, eventRows(bson.M{}, bson.M{"parentEventId": "e", "full": true})), 200, "waitlist"},
		{"open", u, run(none, eventRows(bson.M{"userId": "u", "role": "Member"}), none, eventRows(bson.M{"parentEventId": "e"})), 200, "join"},
		{"no slot", u, run(none, none, none, none), 200, "join"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			plan, status := PrepareJoin(t.Context(), db.DB, tc.user, "e", "s", "pay", "")
			if status != tc.status || len(db.Commands) != len(tc.steps) || status == 200 && plan.Kind != tc.kind {
				t.Fatal(status, plan, len(db.Commands))
			}
			if tc.name == "locked" && plan.InitialResult["reason"] != "tournament-registration-closed" || tc.name == "full" && !plan.Pending {
				t.Fatal(plan)
			}
		})
	}
	canonical := bson.M{"ownerUserId": "c", "creatorUserId": "c", "acceptedMembers": 2}
	records := eventRows(bson.M{}, canonical, bson.M{}, bson.M{"acceptedMembers": 1, "ownerUserId": "c", "creatorUserId": "c"}, bson.M{"acceptedMembers": 4, "ownerUserId": "c", "creatorUserId": "c"})
	if best, err := JoinEventRecord(t.Context(), testdb.Offline(t, records).DB, "e", false); err != nil || best["acceptedMembers"] != int32(4) {
		t.Fatal(best, err)
	}
}

func TestApplyJoin(t *testing.T) {
	none, fail, ok, miss := eventRows(), testdb.Failure(), testdb.Written(1), testdb.Written(0)
	e := bson.M{"sourceId": "e", "creatorUserId": "c"}
	locked := bson.M{"sourceId": "e", "subEvents": bson.A{bson.M{"tournamentLeaderboardType": "score", "stageStatus": "SR"}}}
	suppressed := eventRows(bson.M{"status": "suppressed", "role": "Admin", "statusBeforeSuppression": "pending", "suppressionRootOwnerId": "p"})
	invite := eventRows(bson.M{"status": "I", "requestKind": "invite", "role": "Manager"})
	payment := eventRows(bson.M{"status": "pending", "requestKind": "payment", "role": "Manager"})
	tail := []bson.D{none, none, none, ok, none}
	saved := func(first ...bson.D) []bson.D { return append(first, tail...) }
	resolve := func(rest ...bson.D) []bson.D { return append(saved(invite, none, ok), rest...) }
	for _, tc := range []struct {
		name     string
		event    bson.M
		decision *joinDecision
		steps    []bson.D
		status   int
		changed  bool
	}{
		{"locked", locked, nil, []bson.D{none}, 403, false}, {"checkout locked", locked, &joinDecision{}, []bson.D{none}, 200, false},
		{"suppressed", e, nil, []bson.D{eventRows(bson.M{"status": "suppressed"})}, 200, false},
		{"missing root", e, nil, []bson.D{eventRows(bson.M{"status": "suppressed", "statusBeforeSuppression": "accepted"})}, 200, false},
		{"payment error", e, nil, []bson.D{payment, fail}, 503, false},
		{"roster", e, &joinDecision{accept: true}, []bson.D{none, fail}, 503, false},
		{"manager", e, nil, []bson.D{none, fail}, 503, false},
		{"duplicate", e, nil, []bson.D{none, none, testdb.DuplicateKey()}, 409, false},
		{"write", e, nil, []bson.D{eventRows(bson.M{"status": "removed"}), none, fail}, 503, false},
		{"race", e, &joinDecision{kind: "approval"}, []bson.D{invite, miss}, 409, false},
		{"restore error", e, &joinDecision{kind: "waitlist"}, []bson.D{suppressed, ok, fail}, 503, false},
		{"restore", e, nil, saved(suppressed, ok, ok), 200, true},
		{"trashed", bson.M{"sourceId": "e", "status": "T"}, nil, saved(suppressed, ok), 200, true},
		{"reconcile", e, nil, []bson.D{none, none, ok, fail}, 503, false},
		{"waitlist", e, &joinDecision{accept: true}, []bson.D{none, none, none, ok, none, fail}, 503, false},
		{"refresh", e, nil, []bson.D{none, none, ok, none, fail}, 503, false},
		{"notify", e, nil, saved(none, none, ok), 503, false},
		{"previous", e, nil, saved(eventRows(bson.M{"status": "pending", "requestKind": "approval", "role": "Manager"}), ok), 200, true},
		{"payment", e, &joinDecision{}, saved(payment, ok), 200, true},
		{"request", e, &joinDecision{accept: true}, resolve(fail), 503, false},
		{"inbox", e, &joinDecision{accept: true}, resolve(ok, fail), 503, false},
		{"audience", e, &joinDecision{accept: true}, resolve(ok, miss, fail), 503, false},
		{"invited", e, &joinDecision{accept: true}, resolve(ok, miss, none, none), 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			d := &eventDelivery{fail: tc.name == "notify"}
			changed, status := applyJoin(t.Context(), db.DB, bson.M{"userId": "u"}, tc.event, d, tc.decision)
			if changed != tc.changed || status != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(changed, status, len(db.Commands), len(tc.steps))
			}
			if tc.name == "invited" && (!tc.decision.accepted || !tc.decision.notice.Invitation) {
				t.Fatal(tc.decision)
			}
			if (tc.name == "payment" || tc.name == "previous") && len(d.intents) > 0 {
				t.Fatal(d.intents)
			}
		})
	}
}

func TestJoinPlanWithSlots(t *testing.T) {
	ctx := t.Context()
	none, fail, ok := eventRows(), testdb.Failure(), testdb.Written(1)
	u := bson.M{"userId": "u"}
	e := bson.M{"sourceId": "e", "slotsEnabled": true, "slotTemplates": bson.A{bson.M{}}}
	slot := bson.M{"sourceId": "s", "parentEventId": "e"}
	if r, status := (&JoinPlan{InitialResult: bson.M{"changed": false}}).Apply(ctx, nil, u, nil, false, ""); status != 200 || r.Result["changed"] != false {
		t.Fatal(r, status)
	}
	if row, err := JoinEventRecord(ctx, nil, "", false); row != nil || err != nil {
		t.Fatal(row, err)
	}
	for _, r := range []bson.M{{"status": "T"}, {"isTrashed": true}} {
		if eventRecordRank(r) != 0 {
			t.Fatal(r)
		}
	}
	accepted := eventRows(bson.M{"status": "accepted"})
	for _, tc := range []struct {
		name   string
		slot   bson.M
		steps  []bson.D
		status int
	}{
		{"apply", slot, []bson.D{fail}, 503},
		{"refresh", slot, []bson.D{accepted, accepted, fail}, 503},
		{"snapshot", nil, []bson.D{accepted, fail}, 503},
		{"slot", slot, []bson.D{accepted, accepted, none, none, none, fail}, 503},
		{"parent", nil, []bson.D{accepted, none, none, fail}, 503},
		{"gone", nil, []bson.D{accepted, none, none, none}, 200},
		{"booked", slot, []bson.D{accepted, none, none, none, ok, none, none, none, ok, none, none, none, none, none, none, none, none, eventRows(e)}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			plan := JoinPlan{Event: e, Slot: tc.slot}
			result, status := plan.Apply(ctx, db.DB, u, new(eventDelivery), true, "session")
			if status != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, len(db.Commands), len(tc.steps))
			}
			if tc.name == "booked" && (len(result.Notices) != 1 || len(result.Changed) != 1 || result.Changed[0] != "s" || result.Result["full"] != true || result.Booking["sourceId"] != "s") {
				t.Fatal(result)
			}
		})
	}
}
