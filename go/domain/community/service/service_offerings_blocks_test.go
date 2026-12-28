package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestBlockedOfferingHiddenBeforePagingAndOnDirectRead(t *testing.T) {
	service := testdb.Rows(offerings, bson.M{"_id": "offer", "ownerAccountId": "owner", "status": "published"})
	for _, sender := range []string{"owner", "viewer"} {
		owner := bson.M{"accountUserId": "owner", "userId": "profile-a"}
		viewer := bson.M{"accountUserId": "viewer", "userId": "profile-b"}
		if sender == "owner" {
			owner["blockedUserIds"] = bson.A{"profile-b"}
		} else {
			viewer["blockedUserIds"] = bson.A{"profile-a"}
		}
		users := testdb.Rows("users", owner, viewer)
		db := testdb.Offline(t, service, users, service, users)
		page, code := OfferingsPage(t.Context(), db.DB, "viewer", OfferingQuery{Scope: "discover", Status: "published", Size: 1})
		if code != 200 || page["total"] != 0 || page["nextCursor"] != nil {
			t.Fatal(page, code)
		}
		if detail, code := OfferingDetail(t.Context(), db.DB, "viewer", "offer"); code != 404 || detail != nil {
			t.Fatal(detail, code)
		}
		if len(db.Commands) != 4 || db.Commands[1].Lookup("projection", "blockedUserIds").AsInt64() != 1 {
			t.Fatal(db.Commands)
		}
	}
}

func TestBlockedProviderCannotBeInvitedDirectly(t *testing.T) {
	db := testdb.Offline(t, testdb.Rows("communityGroups", bson.M{"policy": bson.M{"workspace": true}}), testdb.Rows("activityMembers", bson.M{"status": "accepted"}),
		testdb.Rows("users", bson.M{"userId": "provider-profile", "blockedUserIds": bson.A{"customer-profile"}}),
		testdb.Rows("users", bson.M{"userId": "customer-profile", "accountUserId": "customer"}))
	if status := checkProvider(t.Context(), db.DB, "customer", "provider", nil); status != 403 || len(db.Commands) != 4 {
		t.Fatal(status, db.Commands)
	}
}
