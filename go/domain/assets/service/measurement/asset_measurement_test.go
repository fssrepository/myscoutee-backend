package measurement

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestBookings(t *testing.T) {
	s := Bookings(bson.M{"$gte": "start"})
	if s.Collection != "assetRequests" || s.Action != "book" || s.User != "$userId" || s.Timestamp != "$requestedAtIso" || s.Filter["status"] != "accepted" || s.Filter["requestedAtIso"].(bson.M)["$gte"] != "start" {
		t.Fatal(s)
	}
}
