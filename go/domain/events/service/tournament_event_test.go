package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestTournamentEventUsesActiveCopyRegardlessOfReadOrder(t *testing.T) {
	active := bson.M{"sourceId": "e", "status": "A", "acceptedMembers": 2, "title": "active"}
	deleted := bson.M{"sourceId": "e", "status": "D", "acceptedMembers": 8, "title": "deleted"}
	smaller := bson.M{"sourceId": "e", "status": "A", "acceptedMembers": 1}
	for _, rows := range []bson.D{eventRows(deleted, active, smaller), eventRows(smaller, active, deleted)} {
		db := testdb.Offline(t, rows)
		state, err := TournamentGroups(t.Context(), db.DB, "e", "u", "u")
		if err != nil || state.Title != "active" {
			t.Errorf("tournament title %q, err %v", state.Title, err)
		}
	}
}
