package repository

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/content/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestPhotoFeedVisibility(t *testing.T) {
	ctx := t.Context()
	viewer := bson.M{"workspaceGroupId": "g", "userId": "v"}
	db := testdb.Offline(t, testdb.Failure(), testdb.Rows(Posts), testdb.Rows(Posts, bson.M{"total": 7}), testdb.Failure(), testdb.Rows(Posts, bson.M{"_id": "a"}))
	if _, err := CountFeed(ctx, db.DB, viewer, "pending", nil); err == nil {
		t.Fatal("missing count failure")
	}
	if n, err := CountFeed(ctx, db.DB, viewer, "public", []string{"hidden"}); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if n, err := CountFeed(ctx, db.DB, viewer, "seen", nil); err != nil || n != 7 {
		t.Fatal(n, err)
	}
	if db.Commands[0].Lookup("pipeline", "0", "$match", "creatorUserId").StringValue() != "v" || db.Commands[1].Lookup("pipeline", "0", "$match", "creatorUserId", "$nin", "1").StringValue() != "v" {
		t.Fatal(db.Commands)
	}
	for i := 1; i <= 2; i++ {
		if db.Commands[i].Lookup("pipeline", "3", "$match", "viewerSeen.0", "$exists").Boolean() != (i == 2) {
			t.Fatal(db.Commands[i])
		}
	}
	if _, err := FeedPage(ctx, db.DB, viewer, "public", nil, 2, 3, nil, 5); err == nil {
		t.Fatal("missing page failure")
	}
	rows, err := FeedPage(ctx, db.DB, viewer, "pending", nil, 2, 3, &dto.FeedCursor{Bucket: 3, ID: "last"}, 5)
	if err != nil || len(rows) != 1 || db.Commands[4].Lookup("pipeline", "2", "$match", "$or", "2", "_id", "$gt").StringValue() != "last" {
		t.Fatal(rows, err)
	}
}

func TestMarkSeenUpsertsOnlyVisibleStringIDs(t *testing.T) {
	viewer := bson.M{"userId": "v"}
	cursor := testdb.Rows(Posts)
	cursor[1].Value.(bson.M)["id"] = int64(1)
	db := testdb.Offline(t, testdb.Failure(), cursor, testdb.Failure(), testdb.Written(1), testdb.Rows(Posts, bson.M{"_id": 5}), testdb.Rows(Posts, bson.M{"_id": "a"}), testdb.Written(1))
	for _, fail := range []bool{true, true, false, false} {
		if err := MarkSeen(t.Context(), db.DB, viewer, []string{"a"}, nil); (err != nil) != fail {
			t.Fatal(err, db.Commands)
		}
	}
	cmd := db.Commands[len(db.Commands)-1]
	if cmd.Lookup("updates", "0", "q", "_id").StringValue() != "v:a" || !cmd.Lookup("updates", "0", "upsert").Boolean() || cmd.Lookup("updates", "0", "u", "$setOnInsert", "postId").StringValue() != "a" {
		t.Fatal(cmd)
	}
}
