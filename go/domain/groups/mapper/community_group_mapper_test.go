package mapper

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestBucketAndVisibility(t *testing.T) {
	for _, tc := range []struct {
		m    bson.M
		want string
	}{
		{bson.M{"status": "accepted", "role": "Admin"}, "hosting"},
		{bson.M{"status": "accepted"}, "participation"},
		{bson.M{"status": "pending", "requestKind": "invite"}, "invitations"},
		{bson.M{"status": "pending"}, "pending"},
		{bson.M{"status": "blocked"}, "trash"},
		{bson.M{"status": "deleted", "requestKind": "invite"}, ""},
		{bson.M{"status": "deleted"}, ""},
		{bson.M{"status": "deleted", "communityAction": "remove", "communityActor": "a", "userId": "b"}, ""},
		{bson.M{"status": "deleted", "communityAction": "remove", "communityActor": "a", "userId": "a"}, "trash"},
		{nil, ""},
	} {
		if got := Bucket(tc.m); got != tc.want {
			t.Fatal(tc.m, got)
		}
	}
	for _, tc := range []struct {
		g       bson.M
		status  string
		visible bool
	}{
		{bson.M{"lifecycleStatus": "deleted"}, "accepted", false},
		{bson.M{"visibility": "invitation"}, "accepted", true},
		{bson.M{"visibility": "invitation"}, "pending", true},
		{bson.M{"visibility": "invitation"}, "", false},
		{bson.M{"lifecycleStatus": "under-review"}, "", false},
		{bson.M{"moderationStatus": "pending"}, "", false},
		{bson.M{"moderationStatus": "accepted"}, "", true},
		{bson.M{}, "", true},
	} {
		if Visible(tc.g, bson.M{"status": tc.status}) != tc.visible {
			t.Fatal(tc)
		}
	}
}

func TestGroupActivityAndRevision(t *testing.T) {
	g := bson.M{"_id": "g", "groupType": "work", "pendingMembers": 3, "moderationPending": 2, "moderationQueueRevision": 13, "policy": bson.M{"workspace": true, "policies": bson.A{bson.M{"id": "a", "private": "hidden"}}}}
	m := bson.M{"status": "accepted", "role": "Admin", "communityUpdates": 1}
	profile := bson.M{"userId": "p", "paymentRefundsPending": 4}
	owner := bson.M{"name": "Anne", "images": bson.A{"pic"}}
	row := Group(g, owner, nil, m, profile, Members{Accepted: 3}, bson.M{"groups_trash": 1})
	if row["activity"] != 10 || row["membersActivity"] != 4 || row["moderationQueueRevision"] != 13 || row["ownerAvatarUrl"] != "pic" || row["acceptedMembers"] != 3 || row["groupType"] != "work" {
		t.Fatal(row)
	}
	if item := row["policy"].(bson.M)["policies"].(bson.A)[0].(bson.M); item["id"] != "a" || item["private"] != nil {
		t.Fatal(item)
	}
	if len(row["revision"].(string)) != 64 || revision(row) != row["revision"] || value(1.25) != "1.2" {
		t.Fatal(row)
	}
	row["name"] = "changed"
	if revision(row) == row["revision"] || len(Summary(row)) == 0 || row["policy"] != nil || row["menuCounters"] != nil {
		t.Fatal(row)
	}
	pending := Workspace(bson.M{"policy": bson.M{}, "groupType": "community"}, bson.M{"status": "pending", "requestKind": "invite"}, profile)
	if pending["activity"] != 1 || pending["groupType"] != "community" || pending["moderationPending"] != 0 {
		t.Fatal(pending)
	}
}

func TestGroupRecovery(t *testing.T) {
	for _, tc := range []struct {
		lifecycle, status, role     string
		hasAdmin, takeOver, restore bool
	}{
		{"under-review", "accepted", "Admin", true, true, false},
		{"under-review", "accepted", "Member", true, false, false},
		{"under-review", "accepted", "Member", false, true, false},
		{"under-review", "pending", "Admin", false, false, false},
		{"deleted", "accepted", "Admin", true, false, false},
		{"deleted", "deleted", "Admin", false, false, true},
		{"deleted", "deleted", "Member", false, false, false},
	} {
		m := bson.M{"userId": "u", "status": tc.status, "role": tc.role, "communityAction": "remove", "communityActor": "u"}
		row := Group(bson.M{"lifecycleStatus": tc.lifecycle}, bson.M{"images": bson.A{}}, nil, m, nil, Members{HasAdmin: tc.hasAdmin}, nil)
		if row["canTakeOver"] != tc.takeOver || row["canRestoreGroup"] != tc.restore || row["groupType"] != "dating" {
			t.Fatal(tc, row)
		}
	}
	if row := Group(bson.M{"lifecycleStatus": "deleted"}, nil, nil, bson.M{"status": "deleted", "role": "Admin"}, nil, Members{}, nil); row["canRestoreGroup"] != false || row["ownerName"] != "" {
		t.Fatal(row)
	}
}

func TestMember(t *testing.T) {
	oid := bson.NewObjectID()
	m := bson.M{"_id": oid, "invitedByUserId": "me"}
	if row := Member(m, bson.M{"images": bson.A{"first", "second"}}, "me"); row["avatarUrl"] != "first" || row["id"] != oid.Hex() || row["invitedByActiveUser"] != true {
		t.Fatal(row)
	}
	for _, user := range []bson.M{nil, {"images": bson.A{}}} {
		if row := Member(bson.M{"_id": "id"}, user, "other"); row["avatarUrl"] != nil || row["id"] != "id" {
			t.Fatal(row)
		}
	}
}
