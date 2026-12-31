package controller

import (
	"context"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/community/dto"
	community "github.com/fssrepository/myscoutee-backend/go/domain/community/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	chat "github.com/fssrepository/myscoutee-base/server/go/domain/chat/controller"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestWriteCampaign(t *testing.T) {
	for _, tc := range []struct {
		method, body string
		want         int
	}{
		{"PUT", "{", 400}, {"PUT", "{}", 400}, {"POST", "{", 400}, {"POST", `{"action":"unknown"}`, 400}, {"POST", `{"action":"publish"}`, 503},
	} {
		db := testdb.Offline(t, append(workspaceSteps("work"), testdb.Failure())...)
		if _, status := writeCampaign(integrationClient(db), integrationRequest(tc.method, "id", "", tc.body)); status != tc.want {
			t.Fatal(tc, status)
		}
	}
	if _, status := writeCampaign(integrationClient(testdb.Offline(t, testdb.Failure())), integrationRequest("PUT", "id", "", "{}")); status != 503 {
		t.Fatal(status)
	}
}

func TestWriteCommunity(t *testing.T) {
	for _, tc := range []struct {
		resource, id, body string
		want               int
	}{
		{"cases", "", "{", 400}, {"cases", "", "{}", 400}, {"cases", "id", "{", 400}, {"cases", "id", `{"action":"edit-offer"}`, 400},
		{"cases", "id", `{"action":"start"}`, 503},
		{"scheduled-tasks", "", "{", 400}, {"scheduled-tasks", "", "{}", 400},
		{"scheduled-tasks", "id", "{", 400}, {"scheduled-tasks", "id", "{}", 400}, {"scheduled-tasks", "id", `{"action":"pause"}`, 503},
		{"announcements", "", "{", 400}, {"announcements", "", "{}", 404},
		{"announcements", "id", "{}", 400}, {"announcements", "id", `{"action":"publish"}`, 503}, {"announcements", "id", `{"action":"close"}`, 503},
		{"services", "id", "{}", 400}, {"services", "id", `{"action":"restore"}`, 503}, {"unknown", "", "{}", 400},
	} {
		db := testdb.Offline(t, append(communitySteps(), testdb.Failure())...)
		got, status := writeCommunity(chat.ChatState{}, tc.resource)(integrationClient(db), integrationRequest("POST", tc.id, "", tc.body))
		if status != tc.want || got != nil {
			t.Errorf("%v got %v %d after %d", tc, got, status, len(db.Commands))
		}
	}
}

func TestCommunityReceipts(t *testing.T) {
	change := &community.CaseChange{Record: bson.M{"status": "open", "version": 2, "title": "private"}}
	change.Conversation.ID = "new"
	save := func(_ context.Context, _ *mongo.Database, actor string, q community.SaveCaseRequest) (*community.CaseChange, int) {
		if actor != "user" || q.Title != "Case" {
			t.Fatal(actor, q)
		}
		return change, 200
	}
	c := integrationClient(testdb.Offline(t))
	got, status := writeCase(c, integrationRequest("POST", "", "", `{"title":"Case"}`), "user", chat.ChatState{}, save)
	if status != 200 || got["id"] != "new" {
		t.Fatal(status, got)
	}
	if _, status := caseReceipt("", change, false); status != 503 {
		t.Fatal(status)
	}
	for _, id := range []string{"", "existing"} {
		got, status := caseReceipt(id, change, true)
		if status != 200 || len(got) != 3 || got["status"] != "open" || got["version"] != 2 || id == "" && got["id"] != "new" || id != "" && got["id"] != id {
			t.Fatal(got, status)
		}
	}
	if _, status := offeringReceipt(bson.M{}, 200); status != 503 {
		t.Fatal(status)
	}
	item := dto.ServiceOffering{ID: new("service"), Status: "draft", Version: new(int64(3)), Title: new("private")}
	got, code := offeringReceipt(bson.M{"service": item}, 200)
	if code != 200 || len(got) != 3 || got["id"] != item.ID || got["version"] != item.Version || got["status"] != "draft" {
		t.Fatal(got, code)
	}
}
