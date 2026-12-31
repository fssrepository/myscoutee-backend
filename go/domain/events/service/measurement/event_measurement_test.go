package measurement

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestEventMeasurementSources(t *testing.T) {
	window := bson.M{"$gte": "start", "$lt": "end"}
	j, h := Joins(window), Hosts(window)
	if j.Collection != "activityMembers" || j.User != "$userId" || j.Filter["ownerType"] != "event" || j.Filter["status"] != "accepted" || j.Filter["actionAtIso"].(bson.M)["$lt"] != "end" {
		t.Fatal(j)
	}
	if h.Collection != "events" || h.User != "$creatorUserId" || h.Filter["generated"].(bson.M)["$ne"] != true || h.Filter["createdDate"].(bson.M)["$gte"] != "start" {
		t.Fatal(h)
	}
}
