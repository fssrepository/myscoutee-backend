// Package testdb provides isolated MongoDB fixtures for Server tests.
package testdb

import (
	"context"
	"slices"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/drivertest"
)

// Mock captures the actual commands for a sequence of offline driver replies.
// The mock does not evaluate filters or write to a database.
type Mock struct {
	DB       *mongo.Database
	Commands []bson.Raw
}

func Rows(collection string, rows ...bson.M) bson.D {
	batch := bson.A{}
	for _, row := range rows {
		batch = append(batch, row)
	}
	return bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(0), "ns": "test." + collection, "firstBatch": batch}}}
}

func Written(n int) bson.D {
	return bson.D{{Key: "ok", Value: 1}, {Key: "n", Value: n}, {Key: "nModified", Value: n}}
}

func Failure() bson.D {
	return bson.D{{Key: "ok", Value: 0}, {Key: "code", Value: 13}, {Key: "errmsg", Value: "write denied"}}
}

func DuplicateKey() bson.D {
	return bson.D{{Key: "ok", Value: 0}, {Key: "code", Value: 11000}, {Key: "errmsg", Value: "duplicate key"}}
}

func Offline(t testing.TB, responses ...bson.D) *Mock {
	t.Helper()
	fixture := new(Mock)
	monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
		if e.CommandName != "endSessions" {
			fixture.Commands = append(fixture.Commands, slices.Clone(e.Command))
		}
	}}
	opts := options.Client().SetMonitor(monitor).SetRetryReads(false).SetRetryWrites(false)
	opts.SetBSONOptions(&options.BSONOptions{DefaultDocumentM: true, ObjectIDAsHexString: true})
	opts.Deployment = drivertest.NewMockDeployment(responses...)
	client, err := mongo.Connect(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.Disconnect(context.Background()); err != nil {
			t.Error(err)
		}
	})
	fixture.DB = client.Database("test")
	return fixture
}
