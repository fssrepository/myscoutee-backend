package mapper

import (
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestHomeShortcutsAndImpressionsDoNotRaiseWorkspaceAttention(t *testing.T) {
	user := bson.M{"activities": bson.M{"feedback": 3, "game": 121, "chats": 793}, "impressionScore": 100, "impressions": bson.M{"host": bson.M{"unreadCount": 2}, "member": bson.M{"unreadCount": 1}}}
	if got := Attention(user); got != 3 {
		t.Fatal(got)
	}
}

func TestWorkspaceProfileAndAdminAttention(t *testing.T) {
	account := bson.M{"userId": "owner", "name": "Owner", "hostTier": "admin", "statusText": "Admin workspace", "email": "private", "operator": true, "activities": bson.M{"feedback": 3, "adminJobs": 1, "adminMetrics": 2, "game": 4, "chat": bson.M{"supportCases": bson.M{"pending": 5}}}}
	if Attention(account) != 15 {
		t.Fatal("admin attention")
	}
	base := WorkspaceProfile(account, groups.BaseIDs[0])
	custom := WorkspaceProfile(account, "custom")
	if base["hostTier"] != "Admin" || custom["hostTier"] != nil || custom["statusText"] != "" || base["userId"] == custom["userId"] || base["email"] != nil || base["operator"] != false || base["name"] != "Owner" {
		t.Fatal(base, custom)
	}
	if profile := WorkspaceProfile(bson.M{"statusText": "available"}, groups.BaseIDs[0]); profile["statusText"] != "available" || profile["hostTier"] != nil {
		t.Fatal(profile)
	}
}
