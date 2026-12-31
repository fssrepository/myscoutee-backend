package service

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestMemberRequestLabels(t *testing.T) {
	for _, tc := range []struct {
		source, kind, want, label string
		asset                     bool
	}{
		{"", "payment", "payment", "Waiting for payment.", false},
		{"", "waitlist", "waitlist", "Waiting for a spot.", false},
		{"", "waitlist-invite", "waitlist-invite", "Invitation pending.", false},
		{"", "approval", "approval", "Waiting for admin approval.", false},
		{"member", "", "join", "Waiting for owner approval.", true},
		{"member", "invite", "invite", "Waiting for admin approval.", false},
		{"", "", "invite", "Invitation pending.", false},
	} {
		m := bson.M{"pendingSource": tc.source, "requestKind": tc.kind}
		if tc.asset {
			m["ownerType"] = "asset"
		}
		source, kind, label := memberRequest(m, "pending")
		if (source == "member") != (tc.source == "member") || kind != tc.want || label != tc.label {
			t.Fatal(tc, source, kind, label)
		}
	}
}

func TestRoomMemberAccess(t *testing.T) {
	const id = "random-room:e:s:1"
	denied := eventPermission(false)
	for _, tc := range []struct {
		name, id, stage string
		sync            bool
		extra           []bson.D
		ok, fail        bool
	}{
		{"sync", id, "s", true, nil, false, false}, {"no stage", id, "", false, nil, false, false}, {"other", "room", "s", false, nil, false, false},
		{"lookup", id, "s", false, []bson.D{testdb.Failure()}, false, true},
		{"wrong type", id, "s", false, []bson.D{eventRows(bson.M{})}, false, false},
		{"random", id, "s", false, append([]bson.D{eventRows(bson.M{"eventType": "random-room"})}, eventPermission(true)...), true, false},
		{"tournament", id, "s", false, append([]bson.D{eventRows(bson.M{"eventType": "tournament-room"})}, denied...), false, false},
	} {
		db := testdb.Offline(t, slices.Concat(denied, tc.extra)...)
		ok, err := memberAccess(t.Context(), db.DB, bson.M{"userId": "u"}, tc.id, "e", tc.stage, tc.sync)
		if ok != tc.ok || (err != nil) != tc.fail || len(db.Commands) != len(denied)+len(tc.extra) {
			t.Fatal(tc.name, ok, err, len(db.Commands))
		}
	}
}

func TestActivityRosterQueries(t *testing.T) {
	fail, none := testdb.Failure(), eventRows()
	member := eventRows(bson.M{"userId": "m"})
	for _, tc := range []struct {
		name, kind, id, event, stage, request string
		sync, pending                         bool
		steps                                 []bson.D
		status                                int
	}{
		{"empty", "event", "", "", "", "", true, false, nil, 200},
		{"unsupported", "other", "a", "", "", "", false, false, nil, 200},
		{"error", "event", "e", "", "", "", true, false, []bson.D{fail}, 503},
		{"denied", "event", "e", "", "", "", false, false, eventPermission(false), 403},
		{"allowed", "event", "e", "", "", "", false, false, append(eventPermission(true), none), 200},
		{"wrong scope", "asset", "a", "e", "", "r", false, false, nil, 200},
		{"read", "asset", "a", "", "", "", false, true, []bson.D{fail}, 503},
		{"scope failure", "asset", "a", "e", "s", "r", false, true, []bson.D{none, fail}, 503},
		{"scoped", "asset", "a", "e", "s", "r", false, true, []bson.D{none, none}, 200},
		{"resource", "asset", "a", "", "", "", false, false, []bson.D{member, fail}, 503},
		{"managers", "event", "e", "", "", "", false, false, append(eventPermission(true), member, none, fail), 503},
		{"history", "asset", "a", "", "", "", false, false, []bson.D{member, none, fail}, 503},
		{"users", "group", "g", "", "", "", true, false, []bson.D{member, none, fail}, 503},
		{"anonymous", "asset", "a", "", "", "", false, false, []bson.D{member, none, none, none}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			q := dto.MembersRequest{Owner: dto.MemberOwner{Kind: tc.kind, ID: tc.id}, EventID: tc.event, SubEventID: tc.stage, AssetRequestID: tc.request}
			u := bson.M{"userId": "u"}
			if tc.name == "anonymous" {
				u = nil
			}
			rows, status := ActivityRoster(t.Context(), db.DB, u, q, tc.pending, tc.sync, nil)
			if status != tc.status || len(db.Commands) != len(tc.steps) || (len(rows) != 0) != (tc.name == "anonymous") {
				t.Fatal(status, len(db.Commands), rows)
			}
		})
	}
}

func TestActivityRosterPrivacy(t *testing.T) {
	member := bson.M{"ownerType": "group", "ownerId": "g", "userId": "a", "role": "Manager", "invitedByUserId": "u", "eventVipInvitation": true, "checkedInByUserId": "blocked", "managerGrantedByUserId": "blocked", "attendanceStatus": "checked-in"}
	members := eventRows(bson.M{}, bson.M{"userId": "deleted", "status": "removed"}, bson.M{"userId": "blocked"}, bson.M{"userId": "b", "invitedByUserId": "u", "managerGrantedByUserId": "u"}, member, bson.M{"userId": "c", "status": "pending", "invitedByUserId": "blocked"}, bson.M{"userId": "d", "status": "disqualified"}, bson.M{"userId": "e", "status": "I"}, bson.M{"userId": "f", "actionAtIso": "2026-02-01", "checkedInByUserId": "u"})
	history := eventRows(member, bson.M{"ownerType": "event"}, bson.M{"userId": "a", "ownerType": "event", "ownerId": "e:slot:k:2026-01-02T10:00:00Z", "actionAtIso": "2026-01-02", "metWhere": "Hall"}, bson.M{"userId": "a", "ownerType": "event", "ownerId": "e:slot:bad"})
	users := eventRows(bson.M{"userId": "a", "name": "Alice", "gender": "woman", "images": bson.A{"avatar"}}, bson.M{"userId": "blocked", "blockedUserIds": bson.A{"u"}})
	db := testdb.Offline(t, members, history, users)
	rows, status := ActivityRoster(t.Context(), db.DB, bson.M{"userId": "u"}, dto.MembersRequest{Owner: dto.MemberOwner{Kind: "group", ID: "g"}}, false, false, func(u bson.M) bson.M { return bson.M{"name": u["name"]} })
	var ids []string
	for _, row := range rows {
		ids = append(ids, memberText(row, "userId"))
	}
	if status != 200 || !slices.Equal(ids, []string{"c", "a", "f", "b", "d", "e"}) {
		t.Fatal(status, ids)
	}
	a := rows[1]
	if a["avatarUrl"] != "avatar" || a["invitedByActiveUser"] != true || a["checkedInByUserId"] != nil || a["managerGrantedByUserId"] != nil || a["attendanceStatus"] != "checked-in" || rows[0]["invitedByUserId"] != "" || rows[3]["invitedByUserId"] != "" || rows[3]["managerGrantedByUserId"] != nil {
		t.Fatal(rows)
	}
	h := a["involvements"].([]bson.M)
	if len(h) != 3 || h[2]["label"] != "Hall · Jan 2" {
		t.Fatal(h)
	}
}
