package testdb

import (
	"errors"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"testing"
)

func TestFixtureError(t *testing.T) {
	problem := errors.New("fixture setup")
	report(nil, t.Fatal)
	var got any
	report(problem, func(args ...any) { got = args[0] })
	if got != problem {
		t.Fatal(got)
	}
}
func TestOfflineReplies(t *testing.T) {
	f := Offline(t, Rows("items", bson.M{"id": 1}), Written(1), DuplicateKey(), Failure())
	c := f.DB.Collection("items")
	ctx := t.Context()
	var item bson.M
	if err := c.FindOne(ctx, bson.M{}).Decode(&item); err != nil || item["id"] != int32(1) {
		t.Fatal(item, err)
	}
	if result, err := c.DeleteOne(ctx, item); err != nil || result.DeletedCount != 1 {
		t.Fatal(result, err)
	}
	if _, err := c.InsertOne(ctx, item); !mongo.IsDuplicateKeyError(err) {
		t.Fatal(err)
	}
	if err := c.FindOne(ctx, item).Err(); err == nil {
		t.Fatal("expected failure")
	}
	f.Respond = func(name string, body bson.M) bson.D {
		if name != "find" || body["filter"].(bson.M)["id"] != int32(1) {
			t.Fatal(name, body)
		}
		return Rows("items")
	}
	if err := c.FindOne(ctx, item).Err(); err != mongo.ErrNoDocuments || len(f.Commands) != 5 {
		t.Fatal(err, len(f.Commands))
	}
}
