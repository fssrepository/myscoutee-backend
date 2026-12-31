package security

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	policy "github.com/fssrepository/myscoutee-base/server/go/domain/access/security/media"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestResourceMediaStopsAtTheFirstOwnerOrReadError(t *testing.T) {
	sources := []string{"communityAnnouncements", "campaigns", "serviceOfferings", "assets", "events", "photoFeedPosts"}
	viewer := bson.M{"userId": "viewer", "workspaceGroupId": "space"}
	admin := bson.M{"userId": "viewer", "hostTier": "Admin"}
	for i, name := range sources {
		t.Run(name+" unavailable", func(t *testing.T) {
			var replies []bson.D
			for _, c := range sources[:i] {
				replies = append(replies, testdb.Rows(c))
			}
			db := testdb.Offline(t, append(replies, testdb.Failure())...)
			found, allowed, err := ResourceMedia(t.Context(), db.DB, viewer, []string{"url"})
			if found || allowed || err == nil || len(db.Commands) != i+1 || db.Commands[i].Lookup("find").StringValue() != name {
				t.Fatal(found, allowed, err, db.Commands)
			}
		})
	}
	for _, tc := range []struct {
		name         string
		index        int
		user, row    bson.M
		found, allow bool
		more         []bson.D
	}{
		{"same workspace", 1, viewer, bson.M{"status": "published", "workspaceGroupId": "space"}, true, true, nil},
		{"different workspace", 1, viewer, bson.M{"status": "published", "workspaceGroupId": "elsewhere"}, true, false, nil},
		{"draft campaign", 1, viewer, bson.M{"status": "draft"}, true, false, nil},
		{"draft offering", 2, viewer, bson.M{"status": "draft"}, true, false, nil},
		{"member offering", 2, viewer, bson.M{"status": "published", "baseGroupId": "space"}, true, true, []bson.D{testdb.Rows("activityMembers", bson.M{})}},
		{"admin review", 3, admin, bson.M{"moderationStatus": "pending"}, true, true, nil},
		{"unavailable asset", 3, viewer, bson.M{"status": "I"}, true, false, nil},
		{"private asset", 3, viewer, bson.M{"status": "active", "visibility": "private", "ownerUserId": "other"}, true, false, nil},
		{"active asset", 3, viewer, bson.M{"status": "A"}, true, true, nil},
		{"admin event", 4, admin, bson.M{"moderationStatus": "pending"}, true, true, nil},
		{"creator", 4, viewer, bson.M{"creatorUserId": "viewer"}, true, true, nil},
		{"organizer", 4, viewer, bson.M{"organizerUserId": "viewer"}, true, true, nil},
		{"invite", 4, viewer, bson.M{"admins": bson.A{"other"}, "invitedMemberUserIds": bson.A{"viewer"}}, true, true, nil},
		{"inactive event", 4, viewer, bson.M{"status": "I"}, true, false, nil},
		{"public event", 4, viewer, bson.M{"status": "active"}, true, true, nil},
		{"visible post", 5, viewer, bson.M{"moderationStatus": "accepted"}, true, true, nil},
		{"moderated post", 5, admin, bson.M{"moderationStatus": "pending"}, true, true, nil},
		{"pending post", 5, viewer, bson.M{"moderationStatus": "pending"}, false, false, nil},
		{"unknown", 5, viewer, nil, false, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var replies []bson.D
			for _, c := range sources[:tc.index] {
				replies = append(replies, testdb.Rows(c))
			}
			result := testdb.Rows(sources[tc.index])
			if tc.row != nil {
				result = testdb.Rows(sources[tc.index], tc.row)
			}
			replies = append(replies, result)
			replies = append(replies, tc.more...)
			db := testdb.Offline(t, replies...)
			found, allowed, err := ResourceMedia(t.Context(), db.DB, tc.user, []string{"url"})
			if found != tc.found || allowed != tc.allow || err != nil || len(db.Commands) != len(replies) {
				t.Fatal(found, allowed, err, db.Commands)
			}
		})
	}
}

func TestAnnouncementMediaUsesAccountMembership(t *testing.T) {
	active := testdb.Rows("communityGroups", bson.M{"lifecycleStatus": "active"})
	member := testdb.Rows("activityMembers", bson.M{"role": "Member"})
	for _, tc := range []struct {
		name, status string
		allow, fail  bool
		steps        []bson.D
	}{
		{"lookup failure", "published", false, true, []bson.D{testdb.Failure()}},
		{"removed", "published", false, false, []bson.D{testdb.Rows("communityGroups")}},
		{"deleted", "published", false, false, []bson.D{testdb.Rows("communityGroups", bson.M{"lifecycleStatus": "deleted"})}},
		{"under review", "published", false, false, []bson.D{testdb.Rows("communityGroups", bson.M{"lifecycleStatus": "under-review"})}},
		{"not a member", "published", false, false, []bson.D{active, testdb.Rows("activityMembers")}},
		{"accepted", "published", true, false, []bson.D{active, member}},
		{"draft", "draft", false, false, []bson.D{active, member}},
		{"admin draft", "draft", true, false, []bson.D{active, testdb.Rows("activityMembers", bson.M{"role": "Admin"})}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := testdb.Rows("communityAnnouncements", bson.M{"communityId": "c", "status": tc.status})
			db := testdb.Offline(t, append([]bson.D{item}, tc.steps...)...)
			found, allowed, err := ResourceMedia(t.Context(), db.DB, bson.M{"userId": "profile", "accountUserId": "account"}, []string{"link"})
			if !found || allowed != tc.allow || (err != nil) != tc.fail {
				t.Fatal(found, allowed, err)
			}
			if len(tc.steps) == 2 {
				q := db.Commands[2].Lookup("filter").Document()
				if q.Lookup("userId").StringValue() != "account" || q.Lookup("ownerId").StringValue() != "c" || q.Lookup("status").StringValue() != "accepted" {
					t.Fatal(q)
				}
			}
		})
	}
}

func TestWorkspaceImageOnlyGrantsSavedReferences(t *testing.T) {
	user := bson.M{"userId": "account", "activeWorkspaceGroupId": "space"}
	urls := policy.VariantURLs("private/images/group-self/upload-entity/photo/small.webp")
	for _, tc := range []struct {
		u    bson.M
		urls []string
	}{{nil, urls}, {user, nil}} {
		if ok, err := workspaceProfileImage(tc.u, tc.urls, nil); ok || err != nil {
			t.Fatal(ok, err)
		}
	}
	db := testdb.Offline(t, testdb.Failure(), testdb.Rows("communityGroups", bson.M{"groupType": "work", "policy": bson.M{"workspace": true}}), testdb.Rows("activityMembers", bson.M{}), testdb.Rows("users", bson.M{"userId": "group-self", "images": bson.A{42, urls[0]}}))
	if found, allowed, err := ResourceMedia(t.Context(), db.DB, user, urls); found || allowed || err == nil {
		t.Fatal(found, allowed, err)
	}
	if found, allowed, err := ResourceMedia(t.Context(), db.DB, user, urls); !found || !allowed || err != nil {
		t.Fatal(found, allowed, err)
	}
}
