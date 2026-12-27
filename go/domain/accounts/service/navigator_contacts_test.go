package service

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/dto"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestContactSaveNormalizesDuplicateAndEmptyEntries(t *testing.T) {
	input := []dto.NavigatorContact{
		{}, {UserID: " member ", Name: "Old"}, {ID: "second"},
		{ID: "member", Name: " New ", Gender: "woman", Methods: []dto.NavigatorContactMethod{
			{Type: "email", Value: " "}, {Type: "unknown", Value: " 123 "}, {Type: " email ", ID: "stable", Value: " a@example.org "},
		}},
	}
	rows := normalizeContacts(input, "now")
	if len(rows) != 2 || rows[0].ID != "member" || rows[0].Name != "New" || rows[0].Gender != "woman" || rows[1].Name != "Contact" || rows[1].UpdatedAtISO != "now" {
		t.Fatalf("contacts %+v", rows)
	}
	methods := rows[0].Methods
	if len(methods) != 2 || methods[0].ID == "" || methods[0].Type != "phone" || methods[0].Value != "123" || methods[1].ID != "stable" || methods[1].Type != "email" || methods[1].Value != "a@example.org" {
		t.Fatalf("methods %+v", methods)
	}
}

func TestChatContactCannotExposePrivateMethodsAcrossWorkspaces(t *testing.T) {
	owner := bson.M{"workspaceGroupId": "group"}
	peer := bson.M{"workspaceGroupId": "group", "userId": "peer", "name": "Alice", "images": bson.A{"avatar"}, "email": "private", "phone": "private"}
	if !availablePeer(owner, peer) {
		t.Fatal("available peer rejected")
	}
	contact := chatContact(peer, "requested", new("approved"))
	if contact.ID != "peer" || contact.AvatarURL != "avatar" || contact.CreatedAtISO != "requested" || contact.UpdatedAtISO != "approved" || contact.Methods == nil || len(contact.Methods) != 0 {
		t.Fatalf("contact %+v", contact)
	}
	for _, blocked := range []bson.M{nil, {"workspaceGroupId": "other"}, {"workspaceGroupId": "group", "deletedAtIso": "now"}, {"workspaceGroupId": "group", "profileStatus": "Deleted"}} {
		if availablePeer(owner, blocked) {
			t.Fatalf("unavailable peer %+v", blocked)
		}
	}
}
