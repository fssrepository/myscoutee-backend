package service

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestChatCandidateAccess(t *testing.T) {
	u := bson.M{"userId": "u"}
	for _, tc := range []struct {
		u     bson.M
		id    string
		steps []bson.D
		fail  bool
	}{
		{nil, "e", nil, false}, {u, "", nil, false}, {u, "e", []bson.D{testdb.Failure()}, true},
		{u, "e", []bson.D{eventRows()}, false}, {u, "e", []bson.D{eventRows(bson.M{"channelType": "event"})}, false},
		{u, "e", []bson.D{eventRows(bson.M{"channelType": "contact"})}, false},
	} {
		db := testdb.Offline(t, tc.steps...)
		r, err := ChatInviteCandidates(t.Context(), db.DB, tc.u, dto.InviteCandidatesRequest{OwnerID: tc.id}, nil)
		if (err != nil) != tc.fail || err == nil && (len(r["items"].([]bson.M)) != 0 || r["items"].([]bson.M) == nil) {
			t.Fatal(r, err)
		}
	}
}

func TestCandidateSources(t *testing.T) {
	u := bson.M{"userId": "u"}
	fail, none, hidden := testdb.Failure(), eventRows(), eventDistinct()
	v := bson.M{"userId": "v", "gender": "woman", "images": bson.A{"avatar"}}
	profile := eventRows(v)
	payment := dto.InviteCandidatesRequest{OwnerType: "asset", OwnerID: "u", Purpose: "payment", PageSize: new(int32(1)), Page: 2}
	parent := dto.InviteCandidatesRequest{OwnerType: "group", OwnerID: "g", ParentOwnerType: "event", ParentOwnerID: "e"}
	override := parent
	override.ExistingMemberUserIDs = []string{"a"}
	override.PendingInviteUserIDs = []string{"v"}
	pending := bson.M{"userId": "v", "status": "pending", "metWhere": "saved"}
	saved := eventRows(bson.M{"userId": "a"}, bson.M{"userId": "host", "organizerOnly": true}, pending, pending)
	asset := dto.InviteCandidatesRequest{OwnerType: "asset", OwnerID: "a", ExistingMemberUserIDs: []string{"v"}}
	community := dto.InviteCandidatesRequest{OwnerType: "community", OwnerID: "c", ParentOwnerType: "invalid", ParentOwnerID: "e"}
	for _, tc := range []struct {
		name  string
		user  bson.M
		q     dto.InviteCandidatesRequest
		steps []bson.D
		fail  bool
		size  int
	}{
		{"invalid", u, dto.InviteCandidatesRequest{OwnerType: "wrong"}, nil, false, 0},
		{"no id", u, dto.InviteCandidatesRequest{OwnerType: "asset"}, nil, false, 0}, {"anonymous", nil, payment, nil, false, 0},
		{"wrong payment", u, dto.InviteCandidatesRequest{OwnerType: "group", OwnerID: "g", Purpose: "payment"}, nil, false, 0},
		{"other", u, dto.InviteCandidatesRequest{OwnerType: "asset", OwnerID: "a", Purpose: "payment"}, nil, false, 0},
		{"first page", u, dto.InviteCandidatesRequest{OwnerType: "asset", OwnerID: "u", Purpose: "payment"}, []bson.D{none}, false, 0},
		{"payment lookup", u, payment, []bson.D{fail}, true, 0}, {"payment count", u, payment, []bson.D{profile, fail}, true, 0},
		{"payment", u, payment, []bson.D{profile, eventRows(bson.M{"n": 3})}, false, 1},
		{"current", u, parent, []bson.D{fail}, true, 0}, {"hidden", u, parent, []bson.D{saved, fail}, true, 0},
		{"parent lookup", u, parent, []bson.D{saved, hidden, fail}, true, 0},
		{"parent count", u, dto.InviteCandidatesRequest{OwnerType: "group", OwnerID: "g", ParentOwnerType: "event", ParentOwnerID: "e", PageSize: new(int32(1))}, []bson.D{saved, hidden, fail}, true, 0},
		{"render", u, parent, []bson.D{saved, hidden, none, fail}, true, 0},
		{"parent", u, parent, []bson.D{saved, hidden, eventRows(bson.M{"userId": "missing"}), profile}, false, 1},
		{"override", u, override, []bson.D{saved, hidden, none, profile}, false, 1},
		{"community parent", u, dto.InviteCandidatesRequest{OwnerType: "community", OwnerID: "g", ParentOwnerType: "event", ParentOwnerID: "e"}, []bson.D{saved, hidden, none}, false, 0},
		{"contacts", u, asset, []bson.D{none, fail}, true, 0},
		{"asset", u, asset, []bson.D{eventRows(bson.M{"userId": "o", "organizerOnly": true}), eventRows(bson.M{"contacts": bson.A{bson.M{"userId": "x"}}}), eventRows(bson.M{"ownerUserId": "x"})}, false, 0},
		{"met", u, community, []bson.D{none, fail}, true, 0},
		{"profiles", u, community, []bson.D{none, eventRows(bson.M{"ownerUserId": "v"}), fail}, true, 0},
		{"community", u, community, []bson.D{eventRows(bson.M{"status": "pending"}, bson.M{"userId": "u", "status": "pending"}, v, pending, bson.M{"status": "pending", "userId": "x", "requestKind": "invite"}, bson.M{"status": "pending", "userId": "y", "requestKind": "invite"}), none, none}, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			page, err := InviteCandidates(t.Context(), db.DB, tc.user, tc.q, func(m bson.M) bson.M { return m })
			if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) || err == nil && len(page["items"].([]bson.M)) != tc.size {
				t.Fatal(err, page, len(db.Commands))
			}
			if tc.size > 0 {
				row := page["items"].([]bson.M)[0]
				if row["avatarUrl"] != "avatar" || row["gender"] != "woman" || tc.name == "parent" && row["metWhere"] != "saved" {
					t.Fatal(row)
				}
			}
		})
	}
}

func TestCandidateMeetingRelevance(t *testing.T) {
	rate := func(date string, score int, where string) bson.M {
		return bson.M{"ownerUserId": "v", "createdDate": date, "affinityScore": score, "eventName": where}
	}
	rates := eventRows(bson.M{}, rate("invalid", 0, "unknown"), rate("2001-01-01T00:00:00Z", 1, "early"), rate("2002-01-01T00:00:00Z", 2, "later"), rate("2002-01-01T00:00:00Z", 5, "best"), rate("2002-01-01T00:00:00Z", 3, "lower"), rate("2000-01-01T00:00:00Z", 9, "old"), rate("2099-01-01T00:00:00Z", 10, "future"), bson.M{"ownerUserId": "w", "createdDate": "2020-01-01T00:00:00Z", "affinityScore": 1})
	profiles := eventRows(bson.M{"userId": "v", "name": "V"}, bson.M{"userId": "w", "name": "W"})
	db := testdb.Offline(t, rates, profiles, profiles)
	page, err := ChatInviteCandidates(t.Context(), db.DB, bson.M{"userId": "u"}, dto.InviteCandidatesRequest{OwnerID: "u", Sort: "relevant"}, func(m bson.M) bson.M { return m })
	if err != nil || page["total"] != int64(2) || page["items"].([]bson.M)[0]["metWhere"] != "best" {
		t.Fatal(page, err)
	}
}
