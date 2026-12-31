package service

import (
	"strconv"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	media "github.com/fssrepository/myscoutee-base/server/go/domain/media/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestDocumentCleanup(t *testing.T) {
	none, fail, w := communityRows(), testdb.Failure(), testdb.Written(1)
	distinct := func(values ...any) bson.D {
		return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: append(bson.A{}, values...)}}
	}
	refs := bson.A{"first", "first"}
	for i := range 33 {
		refs = append(refs, strconv.Itoa(i))
	}
	batch := communityRows(bson.M{"_id": "a", "pendingDocumentDeletes": refs})
	one := communityRows(bson.M{"_id": "a", "pendingDocumentDeletes": bson.A{"first"}})
	empty := communityRows(bson.M{"_id": "a"})
	for _, tc := range []struct {
		name        string
		steps       []bson.D
		fail, retry bool
	}{
		{"scan", []bson.D{fail}, true, false},
		{"idle", []bson.D{none}, false, false},
		{"check references", []bson.D{one, fail}, true, false},
		{"enqueue", []bson.D{one, distinct(), distinct(), fail}, true, false},
		{"pull", []bson.D{one, distinct(), distinct("first"), fail}, true, false},
		{"unset", []bson.D{empty, fail}, true, false},
		{"finished", []bson.D{empty, w, none}, false, false},
		{"retained", []bson.D{one, distinct("first"), distinct(), w, w, none}, false, false},
		{"batch", []bson.D{batch, distinct("first"), distinct("0"), w, w, w, one}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			subs := communitySubscriptions{}
			WatchDocumentDeletion(subs, media.MediaDeletionProcessor{DB: db.DB})
			wake, err := subs["community-document-deletion"].Run(t.Context())
			if (err != nil) != tc.fail || wake.IsZero() == tc.retry || len(db.Commands) != len(tc.steps) {
				t.Fatal(wake, err, len(db.Commands))
			}
			if tc.name == "batch" {
				enqueued, _ := db.Commands[3].Lookup("updates").Array().Values()
				pulled, _ := db.Commands[4].Lookup("updates", "0", "u", "$pullAll", "pendingDocumentDeletes").Array().Values()
				if len(enqueued) != 30 || len(pulled) != 32 || pulled[31].StringValue() != "30" {
					t.Fatal(len(enqueued), pulled)
				}
			}
		})
	}
}
