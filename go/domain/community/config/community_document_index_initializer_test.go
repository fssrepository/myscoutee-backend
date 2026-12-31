package config

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestCommunityIndexesStopAtFirstFailure(t *testing.T) {
	names := []string{"communityScheduledTasks", "serviceOfferings", "communityProviders", "serviceCases", "communityAnnouncements"}
	for stop := 0; stop <= len(names); stop++ {
		steps := make([]bson.D, len(names))
		for i := range steps {
			steps[i] = testdb.Written(1)
		}
		if stop < len(names) {
			steps[stop] = testdb.Failure()
		}
		db := testdb.Offline(t, steps...)
		err := EnsureIndexes(t.Context(), db.DB)
		if (err == nil) != (stop == len(names)) || len(db.Commands) != min(stop+1, len(names)) {
			t.Fatal(stop, err, len(db.Commands))
		}
		for i, cmd := range db.Commands {
			if cmd.Lookup("createIndexes").StringValue() != names[i] {
				t.Fatal(i, cmd)
			}
		}
		if err == nil && !db.Commands[4].Lookup("indexes", "6", "partialFilterExpression", "documentCleanupPending").Boolean() {
			t.Fatal("missing cleanup filter")
		}
	}
}
