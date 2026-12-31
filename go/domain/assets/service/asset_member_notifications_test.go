package service

import (
	"errors"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestAssetMemberNotices(t *testing.T) {
	pending, accepted, deleted := borrowRequest("u", "pending"), borrowRequest("u", "accepted"), borrowRequest("u", "D")
	invite, joined := borrowRequest("u", "pending"), borrowRequest("u", "accepted")
	invite["requestKind"] = "invite"
	invite["requestedAtIso"] = "then"
	joined["requestKind"] = "invite"
	for _, tc := range []struct {
		name                   string
		prev, next             bson.M
		actor, kind, recipient string
	}{
		{"apply", nil, pending, "u", "asset-admin-join-request", "owner"},
		{"invite", nil, invite, "owner", "asset-member-invite", "u"},
		{"accept", pending, accepted, "owner", "asset-member-request-accepted", "u"},
		{"accept own", pending, accepted, "u", "", ""},
		{"join", invite, joined, "u", "asset-invitation-accepted", "owner"},
		{"unchanged", accepted, accepted, "u", "", ""},
		{"pending again", accepted, pending, "u", "asset-admin-join-request", "owner"},
		{"silent", pending, pending, "u", "", ""},
		{"new approved", nil, accepted, "owner", "", ""},
		{"cancel", pending, deleted, "u", "", ""},
		{"leave", accepted, deleted, "u", "asset-member-left", "owner"},
		{"decline", invite, nil, "u", "asset-invitation-declined", "owner"},
		{"remove", accepted, nil, "owner", "asset-member-removed", "u"},
		{"withdraw", invite, nil, "owner", "asset-member-invitation-withdrawn", "u"},
		{"refuse", pending, nil, "owner", "asset-member-request-declined", "u"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, after := assetWithRequests(), assetWithRequests()
			if tc.prev != nil {
				before = assetWithRequests(tc.prev)
			}
			if tc.next != nil {
				after = assetWithRequests(tc.next)
			}
			after["updatedDate"] = "now"
			ns := assetMemberNotices(before, after, "e", "s", tc.actor, []string{"owner", "u"})
			if tc.kind == "" {
				if len(ns) != 0 {
					t.Fatal(ns)
				}
				return
			}
			if len(ns) != 1 || ns[0].Type != tc.kind || ns[0].RecipientUserIDs[0] != tc.recipient || ns[0].Payload["requestId"] != "r" {
				t.Fatal(ns)
			}
			p := ns[0].Payload
			if tc.kind == "asset-member-invite" && p["requestedAtIso"] != "then" || tc.next != nil && tc.kind == "asset-invitation-accepted" && p["acceptedAtIso"] != "now" || tc.kind == "asset-admin-join-request" && len(ns[0].RecipientUserIDs) != 1 {
				t.Fatal(ns)
			}
		})
	}
	ignored := assetWithRequests(deleted, bson.M{"userId": "v"}, bson.M{}, bson.M{"id": "anon"}, bson.M{"id": "m", "userId": "v", "requestKind": "manual"}, bson.M{"userId": "v", "booking": bson.M{"eventId": "e"}})
	if n := assetMemberNotices(ignored, ignored, "", "", "", nil); len(n) != 0 {
		t.Fatal(n)
	}
	for _, scope := range [][2]string{{"other", "s"}, {"e", "other"}} {
		if n := assetMemberNotices(nil, assetWithRequests(pending), scope[0], scope[1], "u", nil); len(n) != 0 {
			t.Fatal(n)
		}
	}
}

func TestAssetNoticeDelivery(t *testing.T) {
	change := ScopedAssetChange{After: assetWithRequests(borrowRequest("u", "pending"))}
	fail, none := testdb.Failure(), assetRows()
	managers := assetRows(bson.M{"userId": "x"}, bson.M{"userId": "y"}, bson.M{"userId": "actor"})
	people := assetRows(bson.M{"userId": "actor"}, bson.M{"userId": "x"}, bson.M{"userId": "y", "status": "D"})
	for _, tc := range []struct {
		steps             []bson.D
		sendFail, wantErr bool
		count             int
	}{
		{[]bson.D{fail}, false, true, 0}, {[]bson.D{managers, fail}, false, true, 0}, {[]bson.D{managers, none}, false, false, 0}, {[]bson.D{managers, people}, true, true, 1}, {[]bson.D{managers, people}, false, false, 1},
	} {
		out := &assetDelivery{}
		if tc.sendFail {
			out.err = errors.New("offline")
		}
		err := change.Notify(t.Context(), testdb.Offline(t, tc.steps...).DB, "", "", "actor", out)
		if (err != nil) != tc.wantErr || len(out.sent) != tc.count || tc.count == 1 && !slices.Equal(out.sent[0].RecipientUserIDs, []string{"x"}) {
			t.Fatal(err, out.sent)
		}
	}
	change.After["ownerReleasedAtIso"] = "then"
	if err := change.Notify(t.Context(), testdb.Offline(t, none).DB, "", "", "actor", nil); err != nil {
		t.Fatal(err)
	}
	a := &assetAudience{users: map[string]bson.M{"x": {}, "y": {"status": "D"}}}
	if err := notifyAssetManager(t.Context(), testdb.Offline(t, fail).DB, change.After, "actor", "u", "Name", true, a, nil); err == nil {
		t.Fatal("missing error")
	}
	for _, revoke := range []bool{false, true} {
		out := &assetDelivery{}
		if err := notifyAssetManager(t.Context(), testdb.Offline(t, managers).DB, change.After, "actor", "u", "Name", revoke, a, out); err != nil || len(out.sent) != 1 || !slices.Equal(out.sent[0].RecipientUserIDs, []string{"u", "x"}) || (out.sent[0].Type == "asset-manager-revoked") != revoke {
			t.Fatal(err, out.sent)
		}
	}
}

func TestAssignmentNotices(t *testing.T) {
	asset := assetWithRequests(borrowRequest("past", "accepted"), borrowRequest("next", "accepted"), borrowRequest("u", "accepted"), borrowRequest("p", "pending"))
	people := assetRows(bson.M{"userId": "u"}, bson.M{"userId": "past"})
	if err := assignmentNotices(t.Context(), nil, nil, nil, "e", "s", "past", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := assignmentNotices(t.Context(), testdb.Offline(t, testdb.Failure()).DB, nil, asset, "e", "s", "past", "next", ""); err == nil {
		t.Fatal("missing profile error")
	}
	out := &assetDelivery{}
	if err := assignmentNotices(t.Context(), testdb.Offline(t, people).DB, out, asset, "e", "s", "past", "", ""); err != nil || len(out.sent) != 1 || out.sent[0].Type != "asset-assignment-takeover-required" {
		t.Fatal(err, out.sent)
	}
	out.sent = nil
	if err := assignmentNotices(t.Context(), testdb.Offline(t, assetRows(), people).DB, out, asset, "e", "s", "past", "next", "pay"); err != nil || len(out.sent) != 2 || out.sent[0].Type != "asset-assignment-taken-over" || out.sent[1].EntityID != "pay" || !slices.Equal(out.sent[1].RecipientUserIDs, []string{"past"}) {
		t.Fatal(err, out.sent)
	}
}
