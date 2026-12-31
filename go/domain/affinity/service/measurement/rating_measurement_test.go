package measurement

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestRateSource(t *testing.T) {
	source := Rates(bson.M{"$gte": "2025"})
	if source.Collection != "userRates" || source.User != "$ownerUserId" || source.Action != "rate" || source.Filter["scoreGiven"].(bson.M)["$gt"] != 0 {
		t.Fatal(source)
	}
	dates := source.Filter["$or"].(bson.A)
	if dates[0].(bson.M)["updatedDate"].(bson.M)["$gte"] != "2025" || dates[1].(bson.M)["createdDate"].(bson.M)["$gte"] != "2025" {
		t.Fatal(dates)
	}
}
