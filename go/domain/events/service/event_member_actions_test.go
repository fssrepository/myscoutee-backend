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

func TestApplyEventRole(t *testing.T) {
	for _, args := range [][3]string{{"", "u", "v"}, {"e", "", "v"}, {"e", "u", ""}} {
		if r, s := ApplyEventRole(t.Context(), nil, args[0], args[1], args[2], ""); s != 200 || r.Changed {
			t.Fatal(r, s)
		}
	}
	fail, ok, miss, none := testdb.Failure(), testdb.Written(1), testdb.Written(0), eventRows()
	e := eventRows(bson.M{"creatorUserId": "u"})
	other := eventRows(bson.M{"creatorUserId": "other"})
	self := func(role, status string) bson.D {
		return eventRows(bson.M{"userId": "u", "role": role, "status": status})
	}
	target := eventRows(bson.M{"userId": "v", "role": "Member"})
	admin := self("Admin", "accepted")
	const promote, step, only = "promote-admin", "step-down-admin", "set-organizer-only"
	for _, tc := range []struct {
		name, action, target string
		steps                []bson.D
		status               int
		changed              bool
	}{
		{"lookup", only, "u", []bson.D{fail}, 503, false}, {"absent", only, "u", []bson.D{none}, 403, false},
		{"roster", only, "u", []bson.D{e, fail}, 503, false}, {"roles", only, "u", []bson.D{e, eventRows(bson.M{}), fail}, 503, false},
		{"unsupported", "other", "v", []bson.D{e, target}, 400, false},
		{"other", only, "v", []bson.D{e, target}, 403, false}, {"member", only, "u", []bson.D{other, self("Member", "accepted")}, 403, false},
		{"absent self", only, "u", []bson.D{e, none}, 200, false}, {"pending", only, "u", []bson.D{e, self("Manager", "pending"), miss}, 200, false},
		{"organizer", only, "u", []bson.D{other, self("Manager", "accepted"), ok, none, none, ok, none}, 200, true},
		{"self", promote, "u", []bson.D{e, admin}, 403, false}, {"no rights", promote, "v", []bson.D{other, target}, 403, false},
		{"no target", promote, "v", []bson.D{e, none}, 403, false}, {"already admin", promote, "v", []bson.D{e, eventRows(bson.M{"userId": "v", "role": "Admin"})}, 403, false},
		{"write", promote, "v", []bson.D{e, target, fail}, 503, false}, {"participation", promote, "v", []bson.D{e, target, ok, fail}, 503, false},
		{"refresh", promote, "v", []bson.D{e, target, ok, none, fail}, 503, false},
		{"promoted", promote, "v", []bson.D{e, target, ok, none, none, none, ok, none}, 200, true},
		{"other step", step, "v", []bson.D{e, target}, 403, false}, {"owner step", step, "u", []bson.D{e, admin}, 403, false},
		{"pending step", step, "u", []bson.D{other, self("Admin", "pending")}, 403, false}, {"member step", step, "u", []bson.D{other, self("Member", "accepted")}, 403, false},
		{"stepped", step, "u", []bson.D{other, admin, ok, none, none, none, ok, none}, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			r, status := ApplyEventRole(t.Context(), db.DB, "e", "u", tc.target, tc.action)
			if r.Changed != tc.changed || status != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(r, status, len(db.Commands))
			}
			if r.Changed {
				set := db.Commands[2].Lookup("updates", "0", "u", "$set").Document()
				if tc.action == only && !set.Lookup("organizerOnly").Boolean() || tc.action != only && (r.Telemetry == "" || (set.Lookup("role").StringValue() == "Admin") != (tc.action == promote)) {
					t.Fatal(set, r)
				}
			}
		})
	}
}

func TestExpirePendingCheckout(t *testing.T) {
	none, ok, fail := eventRows(), testdb.Written(1), testdb.Failure()
	payment := eventRows(bson.M{"status": "pending", "requestKind": "payment", "actionAtIso": "then"})
	for _, tc := range []struct {
		name          string
		steps         []bson.D
		fail, changed bool
	}{
		{"check", nil, true, false}, {"keep", nil, false, false}, {"read", []bson.D{fail}, true, false}, {"absent", []bson.D{none}, false, false},
		{"accepted", []bson.D{eventRows(bson.M{"status": "accepted"})}, false, false}, {"invited", []bson.D{eventRows(bson.M{"status": "pending", "requestKind": "invite"})}, false, false},
		{"write", []bson.D{payment, fail}, true, false}, {"raced", []bson.D{payment, testdb.Written(0)}, false, false}, {"expired", []bson.D{payment, ok, none, none, ok, none}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			changed, err := ExpirePendingCheckout(t.Context(), db.DB, "e", "u", "now", func() (bool, error) {
				if tc.name == "check" {
					return false, errors.New("basket")
				}
				return tc.name == "keep", nil
			})
			if changed != tc.changed || (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
				t.Fatal(changed, err, len(db.Commands))
			}
			if changed && db.Commands[1].Lookup("updates", "0", "q", "actionAtIso").StringValue() != "then" {
				t.Fatal(db.Commands)
			}
		})
	}
}

func TestMemberActionMissingKeys(t *testing.T) {
	for _, args := range [][3]string{{"", "e", "v"}, {"u", "", "v"}, {"u", "e", ""}} {
		u := bson.M{"userId": args[0]}
		if _, s := ApproveEventMember(t.Context(), nil, u, args[1], args[2], nil, nil); s != 400 {
			t.Fatal(s)
		}
		if _, s := ChangeEventMemberStatus(t.Context(), nil, u, args[1], args[2], "reinstate", nil); s != 400 {
			t.Fatal(s)
		}
	}
}

func TestJoinedAudience(t *testing.T) {
	rows := []bson.M{{"userId": "v", "role": "Member"}, {"userId": "u", "role": "Admin"}, {"userId": "m", "role": "Manager"}, {"userId": "w", "role": "Member"}, {"userId": "p", "status": "pending", "role": "Member"}, {"userId": "d", "status": "deleted"}}
	for _, tc := range []struct {
		event   bson.M
		invited bool
		want    []string
	}{
		{bson.M{"sourceId": "e", "blindMode": "Blind Event"}, true, []string{"u", "m"}},
		{bson.M{"sourceId": "e"}, true, []string{"u", "m", "w", "p"}},
		{bson.M{"sourceId": "e", "parentEventId": "p"}, false, nil},
	} {
		db := testdb.Offline(t, eventRows(bson.M{"name": "Guest"}), eventRows())
		r, status := joinedAudience(t.Context(), db.DB, &EventApproval{Event: tc.event}, rows, "v", tc.invited)
		if status != 200 || !slices.Equal(r.Recipients, tc.want) || r.MemberName != "Guest" || r.Invitation != tc.invited {
			t.Fatal(status, r)
		}
	}
}

func TestApproveMember(t *testing.T) {
	fail, ok, none := testdb.Failure(), testdb.Written(1), eventRows()
	event := func(total int) bson.D {
		return eventRows(bson.M{"sourceId": "e", "creatorUserId": "u", "capacityTotal": total})
	}
	main := event(2)
	policy := memberPolicy("actorCanManageMembers")
	current := bson.M{"userId": "v", "status": "pending", "requestKind": "approval", "actionAtIso": "then"}
	rows := eventRows(current, current, bson.M{}, bson.M{"userId": "u", "organizerOnly": true}, bson.M{"userId": "m"}, bson.M{"userId": "w", "status": "pending"})
	locked := eventRows(bson.M{"sourceId": "e", "subEvents": bson.A{bson.M{}, bson.M{"tournamentLeaderboardType": "score", "stageStatus": "S"}}})
	run := func(e, m bson.D, steps ...bson.D) []bson.D {
		return append([]bson.D{e, m, main, policy, none}, steps...)
	}
	apply := func(steps ...bson.D) []bson.D { return run(main, rows, steps...) }
	paid := &dto.CheckoutBasket{TotalAmount: 10, CheckoutSessionID: new("s")}
	due := &dto.CheckoutBasket{TotalAmount: 10}
	complete := []bson.D{ok, none, none, none, ok, none}
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		basket *dto.CheckoutBasket
		expire bool
		status int
		result bool
	}{
		{"event", []bson.D{fail}, nil, false, 503, false}, {"absent", []bson.D{none}, nil, false, 403, false},
		{"workspace", []bson.D{eventRows(bson.M{"workspaceGroupId": "other"})}, nil, false, 403, false},
		{"members", []bson.D{main, fail}, nil, false, 503, false}, {"access", []bson.D{main, rows, fail}, nil, false, 503, false},
		{"denied", []bson.D{main, rows, none, none, policy, none}, nil, false, 403, false},
		{"missing", run(main, none), nil, false, 200, false},
		{"invite", run(main, eventRows(bson.M{"userId": "v", "status": "pending", "requestKind": "invite"})), nil, false, 200, false},
		{"payment", run(main, eventRows(bson.M{"userId": "v", "status": "pending", "requestKind": "payment"})), nil, false, 200, false},
		{"locked", run(locked, rows), nil, false, 409, false}, {"check", apply(), nil, false, 503, false},
		{"pay", apply(), &dto.CheckoutBasket{Items: []dto.CheckoutBasketItem{{Status: "pay"}}}, true, 200, false},
		{"live", apply(), &dto.CheckoutBasket{Items: []dto.CheckoutBasketItem{{ExpiresAtISO: "2099"}}}, true, 200, false},
		{"expire", apply(fail), nil, true, 503, false}, {"gone", apply(none), nil, true, 200, false},
		{"expired", apply(rows, ok, none, none, ok, none), &dto.CheckoutBasket{Items: []dto.CheckoutBasketItem{{ExpiresAtISO: "2000"}}}, true, 200, true},
		{"full", run(event(1), rows), paid, false, 200, false}, {"save", run(event(0), rows, fail), nil, false, 503, false},
		{"raced", apply(testdb.Written(0)), &dto.CheckoutBasket{}, false, 200, false},
		{"finish", apply(ok), nil, false, 503, false}, {"participation", apply(ok, fail), nil, false, 503, false},
		{"snapshot", apply(ok, none, fail), nil, false, 503, false}, {"awaiting", apply(complete...), due, false, 200, true},
		{"name", apply(slices.Concat(complete, []bson.D{fail})...), nil, false, 503, false},
		{"managers", apply(slices.Concat(complete, []bson.D{none, fail})...), nil, false, 503, false},
		{"accepted", apply(slices.Concat(complete, []bson.D{eventRows(bson.M{"name": ""}), none})...), paid, false, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			check := func(_ context.Context, _ *mongo.Database, target, id, action, now string) (*dto.CheckoutBasket, bool, error) {
				if target != "v" || id != "e" || action != "then" {
					t.Fatal(target, id, action)
				}
				if tc.name == "check" {
					return nil, false, errors.New("check")
				}
				return tc.basket, tc.expire, nil
			}
			finish := func(_ context.Context, _ *mongo.Database, target, id string, waiting bool) error {
				if tc.name == "finish" {
					return errors.New("finish")
				}
				if waiting != (tc.name == "awaiting") {
					t.Fatal(waiting)
				}
				return nil
			}
			r, status := ApproveEventMember(t.Context(), db.DB, bson.M{"userId": "u"}, "e", "v", check, finish)
			if status != tc.status || (r != nil) != tc.result || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, r, len(db.Commands), len(tc.steps))
			}
			if r != nil && (r.Expired != tc.expire || r.AwaitingPayment != (tc.name == "awaiting") || tc.name == "accepted" && !slices.Equal(r.Recipients, []string{"u", "m"})) {
				t.Fatal(r)
			}
		})
	}
}

func TestEventDisqualificationAndReinstatement(t *testing.T) {
	fail, none, miss, ok := testdb.Failure(), eventRows(), testdb.Written(0), testdb.Written(1)
	event := eventRows(bson.M{"sourceId": "e", "creatorUserId": "u"})
	accepted := eventRows(bson.M{"status": "accepted", "userId": "v", "role": "Member"})
	disqualified := eventRows(bson.M{"status": "disqualified"})
	policy := memberPolicy("actorCanManageMembers")
	rooms := eventDistinct("room")
	run := func(row bson.D, steps ...bson.D) []bson.D {
		return append([]bson.D{event, row, event, policy, none}, steps...)
	}
	update := func(steps ...bson.D) []bson.D { return run(accepted, append([]bson.D{none, ok}, steps...)...) }
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		status int
		action string
	}{
		{"invalid", nil, 400, ""}, {"event", []bson.D{fail}, 503, ""}, {"absent", []bson.D{none}, 403, ""},
		{"workspace", []bson.D{eventRows(bson.M{"workspaceGroupId": "different"})}, 403, ""},
		{"read", []bson.D{event, fail}, 503, ""}, {"access", []bson.D{event, accepted, fail}, 503, ""},
		{"denied", []bson.D{event, accepted, none, none, policy, none}, 403, ""},
		{"missing", run(none), 200, ""}, {"already", run(disqualified), 200, ""},
		{"name", run(accepted, fail), 503, ""}, {"write", run(accepted, none, fail), 503, ""}, {"conflict", run(accepted, none, miss), 409, ""},
		{"rooms", update(fail), 503, ""}, {"affected", update(rooms, fail), 503, ""}, {"patch", update(rooms, rooms, fail), 503, ""},
		{"refresh", update(rooms, rooms, ok, fail), 503, ""},
		{"finish", run(disqualified, none, ok, eventDistinct()), 503, ""},
		{"reconcile", update(rooms, eventDistinct(), fail), 503, ""}, {"snapshot", update(eventDistinct(), none, fail), 503, ""},
		{"save", update(eventDistinct(), none, none, none, fail), 503, ""},
		{"disqualified", update(rooms, rooms, ok, none, none, ok, event, none, none, none, ok, none), 200, "disqualified"},
		{"reinstated", run(disqualified, none, ok, eventDistinct(), none, none, accepted, ok, none), 200, "reinstated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			action := "disqualify"
			if tc.name == "reinstated" || tc.name == "finish" {
				action = "reinstate"
			} else if tc.name == "invalid" {
				action = "other"
			}
			finished := false
			finish := func(context.Context, *mongo.Database, string, string, bool) error {
				finished = true
				if tc.name == "finish" {
					return errors.New("finish")
				}
				return nil
			}
			r, status := ChangeEventMemberStatus(t.Context(), db.DB, bson.M{"userId": "u"}, "e", "v", action, finish)
			if status != tc.status || (r != nil) != (tc.action != "") || len(db.Commands) != len(tc.steps) || finished != (action == "reinstate") {
				t.Fatal(status, r, len(db.Commands), len(tc.steps), finished)
			}
			if r != nil && (r.Action != tc.action || tc.action == "reinstated" && !slices.Equal(r.Accepted, []string{"v"}) || tc.action == "disqualified" && len(r.Tournament) != 1) {
				t.Fatal(r)
			}
		})
	}
}
