package service

import (
	"maps"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestMembershipPermissions(t *testing.T) {
	g, _, host := groupData()
	g["ownerUserId"] = "owner"
	me := bson.M{"userId": "me", "status": "accepted"}
	other := bson.M{"userId": "u", "status": "accepted"}
	owner := bson.M{"userId": "owner", "status": "accepted", "role": "Admin", "managerGrantedByUserId": "me"}
	manager := bson.M{"userId": "u", "status": "accepted", "role": "Admin"}
	granted := bson.M{"userId": "u", "status": "accepted", "role": "Admin", "managerGrantedByUserId": "me"}
	pending := bson.M{"userId": "u", "status": "pending", "requestKind": "join"}
	invited := bson.M{"userId": "me", "status": "pending", "requestKind": "invite"}
	blocked := bson.M{"userId": "me", "status": "blocked"}
	removed := bson.M{"userId": "me", "status": "deleted", "communityAction": "remove", "communityActor": "me", "role": "Member"}
	left := maps.Clone(removed)
	left["role"] = "Admin"
	for _, tc := range []struct {
		action      string
		own, target bson.M
		field       string
		want        any
	}{
		{"restore", removed, removed, "status", "accepted"},
		{"restore", left, left, "role", "Member"},
		{"restore", blocked, blocked, "status", "pending"},
		{"accept", invited, invited, "status", "accepted"},
		{"accept", host, pending, "requestKind", nil},
		{"remove", host, other, "status", "blocked"},
		{"remove", host, pending, "status", "blocked"},
		{"remove", me, me, "status", "deleted"},
		{"grant-vote", host, other, "votingEligible", true},
		{"revoke-vote", host, other, "votingEligible", false},
		{"promote-admin", host, other, "managerGrantedByUserId", "me"},
		{"revoke-admin", host, granted, "role", "Member"},
		{"step-down-admin", host, host, "role", "Member"},
		{"set-organizer-only", host, host, "organizerOnly", true},
		{"set-participant", host, host, "organizerOnly", false},
	} {
		target := maps.Clone(tc.target)
		if code := applyAction(t.Context(), nil, g, tc.own, target, "me", tc.action); code != 200 || target[tc.field] != tc.want || target["communityActor"] != "me" || target["communityAction"] != tc.action || text(target, "actionAtIso") == "" {
			t.Fatal(tc, code, target)
		}
	}
	for _, tc := range []struct {
		action      string
		own, target bson.M
	}{
		{"restore", host, other}, {"restore", me, me}, {"restore", host, bson.M{"userId": "me", "status": "deleted", "role": "Admin"}},
		{"accept", host, other}, {"accept", host, bson.M{"requestKind": "invite", "status": "pending", "userId": "u"}}, {"accept", me, pending}, {"accept", host, bson.M{"status": "pending", "userId": "me"}},
		{"remove", host, blocked}, {"remove", me, other}, {"remove", host, owner}, {"remove", host, manager},
		{"grant-vote", me, other}, {"revoke-vote", host, pending},
		{"promote-admin", me, other}, {"promote-admin", host, host}, {"promote-admin", host, pending}, {"promote-admin", host, manager},
		{"step-down-admin", host, other}, {"step-down-admin", host, manager}, {"revoke-admin", me, manager}, {"revoke-admin", host, host}, {"revoke-admin", host, owner}, {"revoke-admin", host, manager},
		{"take-over", host, other}, {"take-over", me, me}, {"set-organizer-only", host, manager}, {"set-participant", me, me},
	} {
		if code := applyAction(t.Context(), nil, g, tc.own, maps.Clone(tc.target), "me", tc.action); code != 403 {
			t.Fatal(tc, code)
		}
	}
}

func TestClaimAndAdmit(t *testing.T) {
	_, user, host := groupData()
	deleted := bson.M{"_id": "g", "lifecycleStatus": "deleted"}
	review := bson.M{"_id": "g", "lifecycleStatus": "under-review"}
	space := bson.M{"_id": "g", "policy": bson.M{"workspace": true}}
	left := bson.M{"userId": "me", "status": "deleted", "communityAction": "remove", "communityActor": "me", "role": "Admin"}
	me := bson.M{"userId": "me", "status": "accepted"}
	pending := bson.M{"userId": "me", "status": "pending", "requestKind": "invite"}
	fail, w := testdb.Failure(), testdb.Written(1)
	for _, tc := range []struct {
		action        string
		group, target bson.M
		steps         []bson.D
		want          int
	}{
		{"remove", deleted, host, nil, 404},
		{"accept", bson.M{"visibility": "invitation"}, user, nil, 404},
		{"grant-vote", review, host, nil, 409},
		{"unknown", space, me, nil, 400},
		{"restore", deleted, left, []bson.D{fail}, 503},
		{"restore", deleted, left, []bson.D{w}, 200},
		{"take-over", review, pending, nil, 403},
		{"take-over", review, me, []bson.D{fail}, 503},
		{"take-over", review, me, []bson.D{memberRows(host)}, 403},
		{"take-over", review, me, []bson.D{memberRows(me), w}, 200},
		{"take-over", review, host, []bson.D{testdb.Written(0)}, 409},
		{"take-over", review, host, []bson.D{w}, 200},
		{"accept", space, pending, []bson.D{fail}, 503},
		{"accept", space, pending, []bson.D{userRows()}, 404},
		{"accept", space, pending, []bson.D{userRows(user), fail}, 503},
		{"accept", space, pending, []bson.D{userRows(user), w}, 200},
	} {
		db := testdb.Offline(t, tc.steps...)
		target := maps.Clone(tc.target)
		code := applyAction(t.Context(), db.DB, tc.group, tc.target, target, "me", tc.action)
		if code != tc.want || len(tc.steps) != len(db.Commands) {
			t.Fatal(tc, code, len(db.Commands))
		}
		if code == 200 && target["status"] != "accepted" {
			t.Fatal(target)
		}
		if code == 200 && tc.action != "accept" {
			cmd := db.Commands[len(db.Commands)-1]
			if target["role"] != "Admin" || cmd.Lookup("updates", "0", "q", "lifecycleStatus").StringValue() != tc.group["lifecycleStatus"] || cmd.Lookup("updates", "0", "u", "$set", "ownerUserId").StringValue() != "me" {
				t.Fatal(target, cmd)
			}
		}
	}
}

func TestGroupOwnerDeparture(t *testing.T) {
	g, _, host := groupData()
	review := bson.M{"_id": "g", "lifecycleStatus": "under-review"}
	manager := bson.M{"userId": "admin", "status": "accepted", "role": "Admin"}
	other := bson.M{"userId": "u", "status": "accepted"}
	pending := bson.M{"userId": "p", "status": "pending"}
	for _, tc := range []struct {
		action               string
		group, before, after bson.M
		remaining            []bson.M
		state, candidate     string
		delta                int64
	}{
		{"remove", g, host, bson.M{"userId": "me"}, nil, "deleted", "", 0},
		{"remove", g, host, host, []bson.M{manager, other}, "under-review", "admin", 0},
		{"step-down-admin", g, host, host, []bson.M{host, other, pending}, "under-review", "u", 0},
		{"set-participant", g, host, host, []bson.M{host}, "", "", 0},
		{"remove", review, other, other, []bson.M{host}, "", "", 0},
		{"remove", g, other, other, []bson.M{pending}, "under-review", "", 0},
		{"restore", g, nil, pending, []bson.M{host}, "", "", 1},
		{"accept", g, pending, other, []bson.M{host}, "", "", -1},
	} {
		db := testdb.Offline(t, testdb.Written(1), testdb.Written(1))
		err := updateGroupAfterAction(t.Context(), db.DB, tc.group, tc.before, tc.after, "me", tc.action, tc.remaining)
		if err != nil || (len(db.Commands) == 1) != (tc.state == "") {
			t.Fatal(tc, err, db.Commands)
		}
		if tc.delta != 0 && db.Commands[0].Lookup("updates", "0", "u", "$inc", "pendingMembers").AsInt64() != tc.delta {
			t.Fatal(db.Commands)
		}
		if tc.state != "" {
			set := db.Commands[1].Lookup("updates", "0", "u", "$set").Document()
			if set.Lookup("lifecycleStatus").StringValue() != tc.state {
				t.Fatal(set)
			}
			candidate, _ := set.Lookup("takeoverCandidates", "0").StringValueOK()
			if candidate != tc.candidate {
				t.Fatal(tc, set)
			}
		}
	}
	for _, before := range []bson.M{pending, other} {
		if err := updateGroupAfterAction(t.Context(), testdb.Offline(t, testdb.Failure()).DB, g, before, other, "me", "accept", nil); err == nil {
			t.Fatal(before)
		}
	}
}

func TestGroupNotifications(t *testing.T) {
	g, _, host := groupData()
	target := bson.M{"userId": "u", "status": "accepted", "actionAtIso": "now"}
	others := []bson.M{host, target, {"userId": "admin", "status": "accepted", "role": "Admin"}, {"userId": "member", "status": "accepted"}, {"status": "pending"}}
	released := bson.M{"_id": "g", "ownerUserId": "u", "lifecycleStatus": "under-review", "ownerReleasedAtIso": "now", "takeoverCandidates": bson.A{"admin", "me"}}
	for _, tc := range []struct {
		action        string
		group, member bson.M
		kind          string
		ids           []string
	}{
		{"remove", released, target, "owner-left", []string{"admin"}},
		{"take-over", bson.M{"takeoverCandidates": bson.A{"admin", "me"}}, target, "takeover", []string{"admin"}},
		{"remove", g, target, "member-removed", []string{"u", "admin"}},
		{"accept", g, target, "member-joined", []string{"u", "admin", "member"}},
		{"accept", bson.M{"hideMembers": true}, target, "member-joined", []string{"u", "admin"}},
		{"restore", g, bson.M{"status": "pending"}, "join-requested", []string{"admin"}},
		{"promote-admin", g, target, "role-changed", []string{"u"}},
	} {
		out := &groupOutbox{}
		if err := memberTransition(t.Context(), out, tc.group, tc.member, "me", tc.action, others); err != nil || len(out.intents) != 1 {
			t.Fatal(tc, err, out.intents)
		}
		got := out.intents[0]
		if got.Type != "community-"+tc.kind || !slices.Equal(got.RecipientUserIDs, tc.ids) || (got.Payload["communityAttention"] == "members") != (tc.kind != "join-requested") {
			t.Fatal(tc, got)
		}
	}
	if err := memberTransition(t.Context(), &groupOutbox{fail: true}, released, target, "me", "remove", others); err == nil {
		t.Fatal("delivery error")
	}
}

func actionReplies() []bson.D {
	g, u, m := groupData()
	return []bson.D{groupRows(g), memberRows(m), memberRows(), userRows(u), userRows(u), memberRows(m), userRows()}
}

func TestActionResult(t *testing.T) {
	g, u, m := groupData()
	target := bson.M{"userId": "u", "status": "accepted"}
	remaining := []bson.M{target, m, m, {"status": "pending"}}
	for _, i := range []int{0, 3, 4, 5, 6} {
		steps := actionReplies()
		steps[i] = testdb.Failure()
		db := testdb.Offline(t, steps...)
		if _, code := actionResult(t.Context(), db.DB, u, g, target, remaining); code != 503 || len(db.Commands) != i+1 {
			t.Fatal(code, len(db.Commands))
		}
	}
	if _, code := actionResult(t.Context(), testdb.Offline(t, userRows()).DB, u, bson.M{"_id": "g", "lifecycleStatus": "deleted"}, target, nil); code != 404 {
		t.Fatal(code)
	}
	for _, person := range []bson.M{target, m, {"userId": "me", "status": "deleted"}} {
		steps := actionReplies()
		steps[3] = userRows()
		if person["status"] == "deleted" {
			steps = steps[3:]
		}
		db := testdb.Offline(t, steps...)
		row, status := actionResult(t.Context(), db.DB, u, bson.M{"_id": "myscoutee-work"}, person, remaining)
		if status != 200 || row["group"].(bson.M)["acceptedMembers"] != 3 || len(db.Commands) != len(steps) {
			t.Fatal(status, row)
		}
	}
}

func TestMemberAction(t *testing.T) {
	g, u, m := groupData()
	target := bson.M{"userId": "u", "_id": "member", "status": "accepted"}
	w, fail := testdb.Written(1), testdb.Failure()
	group, host, member := groupRows(g), memberRows(m), memberRows(target)
	steps := append([]bson.D{group, member, host, w, w, w, memberRows(m, target), w, group}, actionReplies()...)
	for _, i := range []int{0, 1, 2, 3, 6, 7, 8, -1} {
		replies := slices.Clone(steps)
		if i >= 0 {
			replies[i] = fail
		}
		db := testdb.Offline(t, replies...)
		got, code := MemberAction(t.Context(), db.DB, u, "g", "u", "grant-vote", nil)
		if i >= 0 {
			if code != 503 || len(db.Commands) != i+1 {
				t.Fatal(i, code, len(db.Commands))
			}
		} else if code != 200 || got["group"].(bson.M)["acceptedMembers"] != 2 || !db.Commands[3].Lookup("updates", "0", "u", "$set", "votingEligible").Boolean() {
			t.Fatal(code, got)
		}
	}
	if _, code := MemberAction(t.Context(), testdb.Offline(t, group, memberRows()).DB, u, "g", "u", "remove", nil); code != 404 {
		t.Fatal(code)
	}
	g["ownerUserId"] = "owner"
	host = memberRows(bson.M{"userId": "owner", "status": "accepted", "role": "Admin"})
	for _, status := range []string{"blocked", "deleted"} {
		id, own := "u", m
		if status == "deleted" {
			id, own = "me", target
		}
		old := maps.Clone(target)
		old["userId"] = id
		replies := []bson.D{group, memberRows(old), memberRows(own), w, w, w, host, w, group, fail}
		db := testdb.Offline(t, replies...)
		if _, code := MemberAction(t.Context(), db.DB, u, "g", id, "remove", nil); code != 503 || len(db.Commands) != 10 || db.Commands[3].Lookup("updates", "0", "u", "$set", "status").StringValue() != status || db.Commands[9].Lookup("updates", "0", "q", "userId").StringValue() != id {
			t.Fatal(status, code, len(db.Commands))
		}
		replies[9] = w
		if status == "deleted" {
			replies = append(replies, actionReplies()[3:]...)
		} else {
			replies = append(replies, actionReplies()...)
		}
		db = testdb.Offline(t, replies...)
		if _, code := MemberAction(t.Context(), db.DB, u, "g", id, "remove", &groupOutbox{}); code != 200 || len(db.Commands) != len(replies) {
			t.Fatal(status, code, len(db.Commands))
		}

	}
}

func TestReplayMembershipAction(t *testing.T) {
	g, u, m := groupData()
	group, host, fail := groupRows(g), memberRows(m), testdb.Failure()
	for _, tc := range []struct {
		action, id string
		admin      bool
		want       int
	}{
		{"grant-vote", "me", false, 403}, {"revoke-vote", "me", false, 403}, {"promote-admin", "u", false, 403}, {"remove", "me", false, 200}, {"promote-admin", "u", true, 503},
	} {
		prev := bson.M{"userId": tc.id, "communityActor": "me", "communityAction": tc.action, "status": "accepted"}
		own := memberRows(bson.M{"userId": "me", "status": "accepted"})
		if tc.admin {
			own = host
		}
		steps := []bson.D{group, memberRows(prev), own}
		if tc.want != 403 {
			steps = append(steps, host, group)
		}
		if tc.want == 200 {
			steps = append(steps, actionReplies()...)
		}
		db := testdb.Offline(t, steps...)
		if _, code := MemberAction(t.Context(), db.DB, u, "g", tc.id, tc.action, &groupOutbox{fail: tc.want == 503}); code != tc.want || len(db.Commands) != len(steps) {
			t.Fatal(tc, code, len(db.Commands))
		}
	}
	g["groupType"] = "community"
	m["communityAction"], m["communityActor"] = "set-participant", "me"
	for _, ok := range []bool{false, true} {
		steps := []bson.D{groupRows(g), memberRows(m), host, host, groupRows(g)}
		want := 503
		if ok {
			steps = append(steps, groupRows(), testdb.Rows("scheduled"), testdb.Rows("cases"), testdb.Rows("announcements"))
			steps = append(steps, actionReplies()...)
			want = 200
		} else {
			steps = append(steps, fail)
		}
		db := testdb.Offline(t, steps...)
		if _, code := MemberAction(t.Context(), db.DB, u, "g", "me", "set-participant", nil); code != want || len(db.Commands) != len(steps) {
			t.Fatal(ok, code, len(db.Commands))
		}
	}
}
