package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func replacementMember(uid, status, role string) bson.M {
	return bson.M{"userId": uid, "role": role, "status": status}
}
func replacementInvite(uid, actor string) bson.M {
	return bson.M{"userId": uid, "role": "Member", "status": "pending", "pendingSource": "admin", "requestKind": "invite", "invitedByUserId": actor}
}
func replacementPlan(kind string, manage bool, current, entries []bson.M) *MemberReplacement {
	p := &MemberReplacement{Kind: kind, Actor: "u", ID: "e", CanManage: manage, Existing: current, Entries: entries, Source: bson.M{"creatorUserId": "c"}}
	if !p.index() {
		panic("duplicate fixture member")
	}
	return p
}
func TestReplacementInviteOnly(t *testing.T) {
	actor := replacementMember("u", "accepted", "Member")
	other := replacementMember("v", "accepted", "Member")
	deleted := replacementMember("v", "deleted", "Member")
	invite := replacementInvite("v", "u")
	pending := replacementInvite("u", "c")
	wait := replacementInvite("v", "")
	wait["requestKind"] = "waitlist-invite"
	admin := replacementInvite("v", "u")
	admin["role"] = "Admin"
	paid := replacementInvite("v", "u")
	paid["requestKind"] = "payment"
	changed := replacementMember("u", "accepted", "Member")
	changed["organizerOnly"] = true
	for _, tc := range []struct {
		name             string
		current, entries []bson.M
		ok               bool
	}{
		{"missing", nil, nil, false}, {"pending", []bson.M{pending}, nil, false}, {"remove", []bson.M{actor}, nil, false},
		{"status", []bson.M{actor}, []bson.M{pending}, false}, {"role", []bson.M{actor}, []bson.M{replacementMember("u", "accepted", "Admin")}, false},
		{"organizer", []bson.M{actor}, []bson.M{changed}, false}, {"inviter", []bson.M{actor, invite}, []bson.M{actor, replacementInvite("v", "other")}, false},
		{"no change", []bson.M{actor}, []bson.M{actor}, false}, {"accepted", []bson.M{actor}, []bson.M{actor, other}, false},
		{"payment", []bson.M{actor}, []bson.M{actor, paid}, false}, {"admin", []bson.M{actor}, []bson.M{actor, admin}, false},
		{"forged", []bson.M{actor}, []bson.M{actor, replacementInvite("v", "x")}, false},
		{"waitlist", []bson.M{actor}, []bson.M{actor, wait}, true}, {"restore", []bson.M{actor, deleted}, []bson.M{actor, invite}, true},
	} {
		p := replacementPlan("event", false, tc.current, tc.entries)
		if p.invitesOnly() != tc.ok || p.validEvent() != tc.ok {
			t.Fatal(tc.name, p.invitesOnly(), p.validEvent())
		}
	}
}
func TestEventReplacementProtectsAdminsAndInvitations(t *testing.T) {
	admin := replacementMember("v", "accepted", "Admin")
	self := replacementMember("u", "accepted", "Admin")
	member := replacementMember("v", "accepted", "Member")
	pending := replacementInvite("v", "u")
	foreign := replacementInvite("v", "other")
	for _, tc := range []struct {
		name             string
		current, entries []bson.M
		ok               bool
	}{
		{"accept others invitation", []bson.M{pending}, []bson.M{member}, false}, {"keep", []bson.M{pending}, []bson.M{pending}, true},
		{"withdraw", []bson.M{pending}, nil, true}, {"decline", []bson.M{replacementInvite("u", "v")}, nil, true}, {"foreign", []bson.M{foreign}, nil, false},
		{"remove admin", []bson.M{admin}, nil, false}, {"demote", []bson.M{admin}, []bson.M{member}, false},
		{"step down", []bson.M{self}, []bson.M{replacementMember("u", "accepted", "Member")}, true},
		{"creator", []bson.M{replacementMember("c", "accepted", "Admin")}, nil, true},
		{"keep admin", []bson.M{admin}, []bson.M{admin}, true}, {"new admin", nil, []bson.M{admin}, false},
		{"pending admin", []bson.M{replacementMember("v", "pending", "Admin")}, []bson.M{admin}, false},
		{"promote", []bson.M{member}, []bson.M{admin}, false}, {"admin promotes", []bson.M{self, member}, []bson.M{self, admin}, true},
	} {
		p := replacementPlan("event", true, tc.current, tc.entries)
		if p.validEvent() != tc.ok {
			t.Fatal(tc.name)
		}
	}
}
func TestManagedReplacement(t *testing.T) {
	actor := replacementMember("u", "accepted", "Member")
	pending := replacementMember("u", "pending", "Member")
	admin := replacementMember("v", "accepted", "Admin")
	member := replacementMember("v", "accepted", "Member")
	deleted := replacementMember("v", "deleted", "Member")
	invite := replacementInvite("v", "u")
	changed := replacementInvite("v", "u")
	changed["pendingSource"] = "member"
	wait := replacementInvite("v", "u")
	wait["requestKind"] = "waitlist-invite"
	for _, tc := range []struct {
		name             string
		manage           bool
		current, entries []bson.M
		ok               bool
	}{
		{"cancel", false, []bson.M{invite}, nil, true}, {"decline", false, []bson.M{replacementInvite("u", "v")}, nil, true},
		{"foreign", true, []bson.M{replacementInvite("v", "a")}, nil, false}, {"accept", true, []bson.M{invite}, []bson.M{member}, false},
		{"source", true, []bson.M{invite}, []bson.M{changed}, false}, {"kind", true, []bson.M{invite}, []bson.M{wait}, false},
		{"kept", false, []bson.M{invite}, []bson.M{invite}, true}, {"remove admin", true, []bson.M{admin}, nil, false},
		{"remove", true, []bson.M{member}, nil, true}, {"leave", false, []bson.M{actor}, nil, true}, {"other", false, []bson.M{member}, nil, false},
		{"role", false, []bson.M{member}, []bson.M{admin}, false}, {"pending", true, []bson.M{pending}, []bson.M{actor}, true},
		{"no actor", false, nil, []bson.M{invite}, false}, {"pending actor", false, []bson.M{pending}, []bson.M{pending, invite}, false},
		{"invite", false, []bson.M{actor, deleted}, []bson.M{actor, invite}, true}, {"wait", false, []bson.M{actor}, []bson.M{actor, wait}, true}, {"add", false, []bson.M{actor}, []bson.M{actor, member}, false},
	} {
		p := replacementPlan("group", tc.manage, tc.current, tc.entries)
		if p.validManaged() != tc.ok {
			t.Fatal(tc.name)
		}
	}
}
func TestPrepareReplacement(t *testing.T) {
	none, fail, hidden := eventRows(), testdb.Failure(), eventDistinct()
	actor := replacementMember("u", "accepted", "Member")
	actor["syncKey"] = "own"
	admin := replacementMember("u", "accepted", "Admin")
	v := replacementMember("v", "accepted", "Member")
	user := bson.M{"userId": "u"}
	creator := eventRows(bson.M{"sourceId": "e", "creatorUserId": "u"})
	asset := eventRows(bson.M{"ownerUserId": "u"})
	event := func(more ...bson.D) []bson.D { return append([]bson.D{none, hidden, creator, none}, more...) }
	for _, tc := range []struct {
		name, kind, id, parent string
		entries                []bson.M
		steps                  []bson.D
		status                 int
	}{
		{"community", "community", "e", "", nil, nil, 405}, {"unknown", "x", "e", "", nil, nil, 200}, {"blank", "group", "", "", nil, nil, 200}, {"actor", "event", "e", "", nil, nil, 401},
		{"lookup", "event", "e", "", nil, []bson.D{fail}, 503}, {"duplicate", "event", "e", "", []bson.M{actor, actor}, []bson.D{none}, 409},
		{"key", "event", "e", "", []bson.M{{"userId": "v", "id": "own"}}, []bson.D{eventRows(actor)}, 409},
		{"hidden lookup", "event", "e", "", nil, []bson.D{none, fail}, 503}, {"hidden member", "event", "e", "", []bson.M{v}, []bson.D{none, eventDistinct("v")}, 403},
		{"event", "event", "e", "", nil, []bson.D{none, hidden, fail}, 503}, {"absent", "event", "e", "", nil, []bson.D{none, hidden, none}, 403},
		{"workspace", "event", "e", "", nil, []bson.D{none, hidden, eventRows(bson.M{"workspaceGroupId": "different"})}, 403},
		{"managers", "event", "e", "", nil, []bson.D{none, hidden, creator, fail}, 503}, {"permission", "event", "e", "", nil, event(fail), 503},
		{"denied", "event", "e", "", nil, event(none, none, memberPolicy("actorCanManageMembers"), none), 403},
		{"asset error", "asset", "a", "", nil, []bson.D{none, hidden, fail}, 503}, {"asset", "asset", "a", "", nil, []bson.D{none, hidden, asset}, 200},
		{"admin", "asset", "a", "", []bson.M{admin}, []bson.D{eventRows(admin), hidden, asset}, 200}, {"no asset", "asset", "a", "", nil, []bson.D{none, hidden, none}, 200},
		{"sub", "subEvent", "e:s", "e", nil, []bson.D{none, hidden, fail}, 503}, {"runtime", "subEvent", "e:s", "e", nil, []bson.D{none, hidden, creator, fail}, 503},
		{"subevent", "subEvent", "e:s", "e", nil, []bson.D{none, hidden, creator, creator}, 200},
		{"unscoped", "subEvent", "e:s", "", nil, []bson.D{none, hidden, creator}, 200},
		{"group", "group", "e:s:g", "e", nil, []bson.D{none, hidden, creator}, 200},
		{"retained", "group", "g", "", []bson.M{{}, {"userId": "u", "id": "own", "role": "Member", "status": "accepted"}}, []bson.D{eventRows(bson.M{}, actor, v, replacementMember("d", "deleted", "Member")), eventDistinct("v", "d", "absent")}, 200},
		{"remove", "group", "g", "", nil, []bson.D{eventRows(replacementMember("u", "pending", "Member"), v), hidden}, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			viewer := user
			if tc.name == "actor" {
				viewer = nil
			}
			p, code := PrepareMemberReplacement(t.Context(), db.DB, viewer, dto.MembersReplaceRequest{Owner: dto.MemberOwner{Kind: tc.kind, ID: tc.id}, EventID: tc.parent, Members: tc.entries})
			if code != tc.status || len(db.Commands) != len(tc.steps) || tc.name == "retained" && (p.hiddenOccupied != 1 || p.requested["v"] == nil) {
				t.Fatal(code, len(db.Commands), p)
			}
		})
	}
}
func TestReplaceMemberWrites(t *testing.T) {
	ctx := t.Context()
	none, ok := eventRows(), testdb.Written(1)
	if code := ReplaceMembers(ctx, nil, nil, dto.MembersReplaceRequest{}, nil); code != 200 {
		t.Fatal(code)
	}
	if code := ReplaceMembers(ctx, nil, nil, dto.MembersReplaceRequest{Owner: dto.MemberOwner{Kind: "community"}}, nil); code != 405 {
		t.Fatal(code)
	}
	for _, capacity := range []int{1, 2} {
		source := eventRows(bson.M{"sourceId": "e", "creatorUserId": "u", "capacityTotal": capacity})
		db := testdb.Offline(t, none, eventDistinct(), source, none, source, memberPolicy("actorCanManageMembers"), none, testdb.Written(2))
		q := dto.MembersReplaceRequest{Owner: dto.MemberOwner{Kind: "event", ID: "e"}, Members: []bson.M{replacementMember("v", "accepted", "Member")}}
		code := ReplaceMembers(ctx, db.DB, bson.M{"userId": "u"}, q, func(p *MemberReplacement, c *ReplacementChanges) int {
			if !slices.Equal(c.Joined, []string{"v"}) || len(c.Members) != 2 || c.Members[1]["role"] != "Admin" {
				t.Fatal(c)
			}
			return p.Save(ctx, db.DB, c)
		})
		if capacity == 1 && code != 409 || capacity == 2 && code != 200 || len(db.Commands) != 6+capacity {
			t.Fatal(capacity, code, len(db.Commands))
		}
	}
	p := replacementPlan("asset", true, nil, nil)
	p.Source = bson.M{"ownerUserId": "u", "city": "Budapest"}
	if c, code := p.Build("now"); code != 200 || c.Members[0]["role"] != "Manager" || c.Members[0]["metWhere"] != "Budapest" {
		t.Fatal(c, code)
	}
	if row := p.buildEntry(replacementMember("x", "accepted", "Admin"), "x", "now", false, false); row["role"] == "Admin" {
		t.Fatal(row)
	}
	if row := p.buildEntry(replacementMember("x", "accepted", "Manager"), "x", "now", false, false); row["role"] != "Manager" {
		t.Fatal(row)
	}
	for _, p := range []MemberReplacement{{Kind: "group"}, {Kind: "asset"}, {Kind: "subEvent"}, {Kind: "subEvent", EventID: "e"}} {
		if err := p.RefreshParent(ctx, nil); err != nil {
			t.Fatal(err)
		}
	}
	p = &MemberReplacement{Kind: "subEvent", ID: "e:s", EventID: "e", SubEventID: "s"}
	if err := p.RefreshParent(ctx, testdb.Offline(t, none, ok, none).DB); err != nil {
		t.Fatal(err)
	}
}

func TestHiddenDeletedMemberIsNotANewInvitation(t *testing.T) {
	actor := replacementMember("u", "accepted", "Member")
	deleted := replacementMember("hidden", "deleted", "Admin")
	entries := []bson.M{{}, actor, replacementInvite("new", "u")}
	for _, kind := range []string{"event", "group"} {
		p := replacementPlan(kind, false, []bson.M{actor, deleted}, entries)
		if !p.preserveHiddenMembers([]string{"hidden"}) || !p.validManaged() || !p.validEvent() {
			t.Fatal(kind, "unmodified hidden history rejected")
		}
		changes, status := p.Build("now")
		if status != 200 || len(changes.Removed) != 0 {
			t.Fatal(status, changes)
		}
		for _, member := range changes.Members {
			if member["userId"] == "hidden" {
				t.Fatal("hidden row rewritten")
			}
		}
		p = replacementPlan(kind, false, []bson.M{actor, deleted}, []bson.M{actor, replacementInvite("hidden", "u")})
		if p.preserveHiddenMembers([]string{"hidden"}) {
			t.Fatal(kind, "explicit edit allowed")
		}
	}
}
func TestReplacementChanges(t *testing.T) {
	current := replacementMember("v", "accepted", "Member")
	current["invitedByUserId"] = "friend"
	current["syncKey"] = "key"
	previous := []bson.M{{}, current, replacementMember("c", "accepted", "Admin"), replacementMember("left", "accepted", "Member"), replacementMember("p", "pending", "Member"), replacementMember("deleted", "removed", "Member"), replacementMember("pending", "pending", "Member")}
	entries := []bson.M{{}, current, replacementMember("pending", "accepted", "Member"), replacementMember("wait", "pending", "Member")}
	p := replacementPlan("event", true, previous, entries)
	c, status := p.Build("now")
	if status != 200 || !slices.Equal(c.Joined, []string{"pending"}) || !slices.Equal(c.Departed, []string{"left"}) || !slices.Equal(c.Removed, []string{"left", "p"}) || c.Members[0]["invitedByUserId"] != "friend" || c.Members[0]["syncKey"] != "key" {
		t.Fatal(status, c)
	}
	if status = p.Save(t.Context(), testdb.Offline(t, testdb.Written(2), testdb.Written(1), testdb.Written(3)).DB, c); status != 200 {
		t.Fatal(status)
	}
	p.hiddenOccupied = 2
	p.Source["capacityTotal"] = 2
	if c, status := p.Build("now"); status != 409 || c != nil {
		t.Fatal(status, c)
	}
	p = replacementPlan("group", true, nil, nil)
	if c, status = p.Build("now"); status != 200 || len(c.Members) != 0 {
		t.Fatal(c, status)
	}
	p = replacementPlan("event", true, nil, []bson.M{replacementMember("c", "accepted", "Admin")})
	if c, status = p.Build("now"); status != 200 || len(c.Members) != 1 || c.Members[0]["role"] != "Admin" {
		t.Fatal(c, status)
	}
}
func TestReplacementInviteHistory(t *testing.T) {
	for _, tc := range []struct {
		name, kind, inviter, role string
		old                       bson.M
		want                      any
		vip                       bool
	}{
		{"kept", "invite", "", "Member", replacementInvite("v", "friend"), "friend", false},
		{"empty inviter", "invite", "", "Member", replacementInvite("v", ""), "u", false},
		{"approval", "approval", "friend", "Member", nil, "friend", false}, {"approval missing", "approval", "", "Member", nil, nil, false},
		{"payment", "payment", "", "Member", nil, nil, false}, {"waiting", "waitlist-invite", "", "Member", nil, "u", false},
		{"admin", "invite", "", "Admin", nil, "u", true}, {"manager", "invite", "", "Manager", nil, "u", true},
		{"participant", "invite", "", "Member", nil, "u", false}, {"outside", "invite", "", "", nil, "u", false},
	} {
		p := replacementPlan("event", true, nil, nil)
		if tc.role != "" {
			p.current["u"] = replacementMember("u", "accepted", tc.role)
		}
		p.current["v"] = tc.old
		entry := replacementInvite("v", tc.inviter)
		entry["requestKind"] = tc.kind
		row := p.buildEntry(entry, "v", "now", false, false)
		if row["invitedByUserId"] != tc.want || (row["eventVipInvitation"] == true) != tc.vip {
			t.Fatal(tc.name, row)
		}
	}
}
func TestFinishMemberReplacement(t *testing.T) {
	none, ok, fail := eventRows(), testdb.Written(1), testdb.Failure()
	p := replacementPlan("event", true, nil, nil)
	p.Source["sourceId"] = "e"
	c := &ReplacementChanges{Joined: []string{"v"}, Departed: []string{"u", "x"}, At: "now"}
	reads := []bson.D{none, none, ok, none, none, none, none, ok, none, none, mingleMembers("v"), mingleMembers("v"), eventRows(bson.M{"userId": "v", "name": "Viewer"})}
	for _, tc := range []struct {
		name string
		cut  int
	}{
		{"waitlist", 0}, {"finalize", 4}, {"participation", 4}, {"members", 5}, {"audience", 9}, {"profiles", 12}, {"notice", 13}, {"complete", 13},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := slices.Clone(reads[:tc.cut])
			if tc.cut < len(reads) && tc.name != "finalize" {
				steps = append(steps, fail)
			}
			db := testdb.Offline(t, steps...)
			d := &eventDelivery{fail: tc.name == "notice"}
			users, messages, err := p.FinishEvent(t.Context(), db.DB, c, d, func(_ context.Context, _ *mongo.Database, uid, id string, paid bool) error {
				if uid != "v" || id != "e" || paid {
					t.Fatal(uid, id, paid)
				}
				if tc.name == "finalize" {
					return errors.New("finalize")
				}
				return nil
			})
			if (err == nil) != (tc.name == "complete") || len(db.Commands) != len(steps) {
				t.Fatal(err, len(db.Commands), len(steps))
			}
			if err == nil && (!slices.Equal(users, []string{"v"}) || len(messages) != 3 || messages[0].Kind != "member-joined" || messages[1].Kind != "member-left" || messages[2].Kind != "member-removed") {
				t.Fatal(users, messages)
			}
		})
	}
}

func TestReplacementRuntimeBoundaries(t *testing.T) {
	for _, id := range []string{"e:group:1", "e:s:group:", "g", "e:s:", "e:g", "e::g"} {
		p := MemberReplacement{EventID: "e", Kind: "group", ID: id}
		if runtime := p.managedRuntime(); runtime != "" {
			t.Fatal(id, runtime)
		}
	}
	m := MemberReplacement{EventID: "e", Kind: "group", ID: "e:mingle-round-1:table:2"}
	if runtime := m.managedRuntime(); runtime != "e" {
		t.Fatal(runtime)
	}
	admin := replacementMember("v", "accepted", "Admin")
	organizer := replacementMember("c", "accepted", "Admin")
	organizer["organizerOnly"] = true
	p := replacementPlan("event", true, []bson.M{admin}, []bson.M{admin, organizer})
	p.Actor = "c"
	p.Source["capacityTotal"] = 1
	if !p.validEvent() {
		t.Fatal("creator cannot retain admins")
	}
	if c, code := p.Build("now"); code != 200 || len(c.Members) != 2 || c.Members[0]["role"] != "Admin" {
		t.Fatal(code, c)
	}
}
