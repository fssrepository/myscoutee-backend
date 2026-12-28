package service

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestInviteCandidatesExcludeBothSidesBeforePagingParentMembers(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("activityMembers"), bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{"c"}}}, testdb.Rows("activityMembers"))
	result, err := InviteCandidates(t.Context(), db.DB, bson.M{"userId": "a", "blockedUserIds": bson.A{"b"}},
		dto.InviteCandidatesRequest{OwnerType: "subEvent", OwnerID: "room", ParentOwnerType: "event", ParentOwnerID: "event", PendingInviteUserIDs: []string{"c", "b"}}, nil)
	if err != nil || result["total"] != int64(0) || len(db.Commands) != 3 {
		t.Fatalf("page %v, error %v, reads %d", result, err, len(db.Commands))
	}
	filter := db.Commands[2].Lookup("filter", "userId", "$nin").Array()
	ids, err := filter.Values()
	if err != nil || len(ids) != 3 {
		t.Fatalf("excluded %v, %v", filter, err)
	}
	excluded := map[string]bool{}
	for _, id := range ids {
		excluded[id.StringValue()] = true
	}
	if !excluded["a"] || !excluded["b"] || !excluded["c"] {
		t.Fatal(filter)
	}
}

func TestInviteCandidatesNewChatStartsWithMetWithoutReadingRoomsOrContacts(t *testing.T) {
	saved := bson.M{"userId": "saved", "name": "Saved"}
	other := bson.M{"userId": "other", "name": "Other"}
	db := testdb.Offline(t,
		testdb.Rows("userRates",
			bson.M{"ownerUserId": "me", "relatedUserId": "saved", "createdDate": "2026-01-03T00:00:00Z"},
			bson.M{"ownerUserId": "me", "relatedUserId": "other", "createdDate": "2026-01-02T00:00:00Z"}),
		testdb.Rows("users", saved, other), testdb.Rows("users", saved, other))
	page, err := ChatInviteCandidates(t.Context(), db.DB, bson.M{"userId": "me"}, dto.InviteCandidatesRequest{
		OwnerType: "chat", OwnerID: "me",
	}, func(u bson.M) bson.M { return u })
	if err != nil || page["total"] != int64(2) || len(db.Commands) != 3 {
		t.Fatal(page, err, db.Commands)
	}
	for i, collection := range []string{"userRates", "users", "users"} {
		if db.Commands[i].Lookup("find").StringValue() != collection {
			t.Fatal(db.Commands[i])
		}
	}
	items := page["items"].([]bson.M)
	if len(items) != 2 || items[0]["userId"] != "saved" || items[1]["userId"] != "other" {
		t.Fatal(items)
	}
}

func TestInviteCandidatesChatUsesMetWithoutReadingContacts(t *testing.T) {
	met := func(id string) bson.M {
		return bson.M{"ownerUserId": "me", "relatedUserId": id, "createdDate": "2026-01-03T00:00:00Z"}
	}
	person := func(id string) bson.M { return bson.M{"userId": id, "name": id} }
	db := testdb.Offline(t,
		testdb.Rows("chats", bson.M{"id": "room", "ownerUserId": "me", "channelType": "contact", "memberIds": bson.A{"me", "member"}, "pendingMemberIds": bson.A{"pending"}}),
		testdb.Rows("userRates", met("saved"), met("unsaved"), met("member"), met("pending")),
		testdb.Rows("users", person("saved"), person("unsaved")),
		testdb.Rows("users", person("saved"), person("unsaved")))
	page, err := ChatInviteCandidates(t.Context(), db.DB, bson.M{"userId": "me"}, dto.InviteCandidatesRequest{
		OwnerType: "chat", OwnerID: "room",
	}, func(u bson.M) bson.M { return u })
	if err != nil || page["total"] != int64(2) || len(page["items"].([]bson.M)) != 2 || len(db.Commands) != 4 {
		t.Fatal(page, err, db.Commands)
	}
	if db.Commands[1].Lookup("find").StringValue() != "userRates" || !db.Commands[1].Lookup("filter", "met").Boolean() {
		t.Fatal(db.Commands[1])
	}
	ids := db.Commands[2].Lookup("filter", "userId", "$in").Array()
	values, _ := ids.Values()
	if len(values) != 2 {
		t.Fatal(ids)
	}
	for _, value := range values {
		if id := value.StringValue(); id != "saved" && id != "unsaved" {
			t.Fatal(ids)
		}
	}
}

func TestInviteCandidatesEventExcludesHiddenBeforeFirstPage(t *testing.T) {
	visible := bson.M{"userId": "visible", "name": "Viv"}
	db := testdb.Offline(t,
		testdb.Rows("activityMembers", bson.M{"userId": "out", "status": "pending"}, bson.M{"userId": "member", "status": "accepted"}),
		testdb.Rows("userRates", bson.M{"ownerUserId": "me", "relatedUserId": "other", "createdDate": "2026-03-03T00:00:00Z"}, bson.M{"ownerUserId": "me", "relatedUserId": "in", "createdDate": "2026-03-01T00:00:00Z"}, bson.M{"ownerUserId": "me", "relatedUserId": "visible", "createdDate": "2026-02-01T00:00:00Z"}),
		testdb.Rows("users", bson.M{"userId": "member", "blockedUserIds": bson.A{"other"}}, bson.M{"userId": "other"}, bson.M{"userId": "in", "blockedUserIds": bson.A{"me"}}, bson.M{"userId": "out"}, visible), testdb.Rows("users", visible))
	size := int32(1)
	page, err := InviteCandidates(t.Context(), db.DB, bson.M{"userId": "me", "blockedUserIds": bson.A{"out"}},
		dto.InviteCandidatesRequest{OwnerType: "event", OwnerID: "party", PageSize: &size}, func(u bson.M) bson.M { return u })
	if err != nil || page["total"] != int64(1) || page["items"].([]bson.M)[0]["userId"] != "visible" {
		t.Fatal(page, err)
	}
}

func TestEventInviteRechecksBlocksBeforeWriting(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("activityMembers"), testdb.Rows("users",
		bson.M{"userId": "host", "blockedUserIds": bson.A{"a"}},
		bson.M{"userId": "a"}, bson.M{"userId": "b", "blockedUserIds": bson.A{"host"}}))
	result, code := persistEventInvites(t.Context(), db.DB, "host", "party", []string{"a", "b"}, bson.M{"sourceId": "party", "creatorUserId": "host"})
	if code != 200 || len(result.Invited) != 0 || len(result.Rejections) != 2 || len(db.Commands) != 2 {
		t.Fatal(code, result, db.Commands)
	}
	for _, row := range result.Rejections {
		if row["reason"] != "unknown" {
			t.Fatal(row)
		}
	}
}

func TestEventInvitePreservesHiddenMembership(t *testing.T) {
	p := MemberReplacement{Kind: "event", ID: "party", Actor: "host", Source: bson.M{"capacityTotal": 1},
		Existing: []bson.M{{"userId": "hidden", "status": "accepted", "role": "Member"}}}
	if !p.index() || !p.preserveHiddenMembers([]string{"hidden", "hidden"}) {
		t.Fatal(p)
	}
	change, status := p.Build("now")
	if status != 200 || len(change.Removed) != 0 || len(change.Members) != 0 || p.hiddenOccupied != 1 {
		t.Fatal(change, status, p)
	}
	p.Entries = []bson.M{{"userId": "hidden", "status": "pending", "requestKind": "invite"}}
	if !p.index() || p.preserveHiddenMembers([]string{"hidden"}) {
		t.Fatal("hidden user could be invited")
	}
}

func TestEventInviteChecksMembersAndNewInviteesWithoutChangingTheRoster(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("activityMembers", bson.M{"userId": "member", "status": "accepted"}, bson.M{"userId": "invited", "status": "pending", "requestKind": "invite"}), testdb.Rows("users",
		bson.M{"userId": "host"}, bson.M{"userId": "member"}, bson.M{"userId": "invited", "blockedUserIds": bson.A{"b"}},
		bson.M{"userId": "a", "blockedUserIds": bson.A{"member"}}, bson.M{"userId": "b"}, bson.M{"userId": "c", "blockedUserIds": bson.A{"d"}}, bson.M{"userId": "d"}))
	result, code := persistEventInvites(t.Context(), db.DB, "host", "party", []string{"a", "b", "c", "d"}, bson.M{"sourceId": "party", "creatorUserId": "host"})
	if code != 200 || len(result.Invited) != 0 || len(result.Rejections) != 4 || len(db.Commands) != 2 {
		t.Fatal(code, result, db.Commands)
	}
}

func TestInviteCandidatesPendingBoundary(t *testing.T) {
	for page := 0; page <= 2; page++ {
		pending := []string{"p1", "p2", "p3"}
		var want []string
		replies := []bson.D{{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{}}}}
		switch page {
		case 0:
			want = []string{"p1", "p2"}
		case 1:
			want = []string{"p3", "m1"}
			replies = append(replies, testdb.Rows("activityMembers", bson.M{"userId": "m1"}))
		case 2:
			want = []string{"m2"}
			replies = append(replies, testdb.Rows("activityMembers", bson.M{"userId": "m2"}))
		}
		if page < 2 {
			replies = append(replies, testdb.Rows("counts", bson.M{"n": 2}))
		}
		users := []bson.M{}
		for _, id := range want {
			users = append(users, bson.M{"userId": id})
		}
		replies = append(replies, testdb.Rows("users", users...))
		db := testdb.Offline(t, replies...)
		p := invitePage{page: page, size: 2, card: func(u bson.M) bson.M { return u }}
		got, err := p.parentMembers(t.Context(), db.DB, bson.M{"userId": "me"}, "event", "event", "subEvent", nil, dto.InviteCandidatesRequest{PendingInviteUserIDs: pending})
		if err != nil || got["total"] != int64(5) {
			t.Fatal(page, got, err)
		}
		items := got["items"].([]bson.M)
		if len(items) != len(want) {
			t.Fatal(items)
		}
		for i, id := range want {
			if items[i]["id"] != id {
				t.Fatal(page, items)
			}
		}
		if page == 1 && db.Commands[1].Lookup("limit").AsInt64() != 1 || page == 2 && db.Commands[1].Lookup("skip").AsInt64() != 1 {
			t.Fatal(page, db.Commands)
		}
	}
}

func TestPaymentCandidatesStayInWorkspaceAndSortByName(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("users", bson.M{"userId": "peer"}))
	p := invitePage{page: 2, size: 3, card: func(u bson.M) bson.M { return u }}
	out, err := p.paymentMembers(t.Context(), db.DB, bson.M{"userId": "me", "workspaceGroupId": "main"})
	if err != nil || out["total"] != int64(7) || len(db.Commands) != 1 {
		t.Fatal(out, err)
	}
	cmd := db.Commands[0]
	if cmd.Lookup("filter", "workspaceGroupId").StringValue() != "main" || cmd.Lookup("sort", "name").AsInt64() != 1 || cmd.Lookup("sort", "userId").AsInt64() != 1 {
		t.Fatal(cmd)
	}
}
