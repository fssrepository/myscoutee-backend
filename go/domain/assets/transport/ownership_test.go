package transport

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-backend/go/internal/testhttp"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	support "github.com/fssrepository/myscoutee-base/server/go/common/transport"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	readEnv  = "MYSCOUTEE_REMOTE_ASSET_OWNERSHIP_READS_READ_TOKEN"
	purgeEnv = "MYSCOUTEE_REMOTE_ASSET_PRIVACY_COMMAND_TOKEN"
)

func TestPrivacyRegistrationRequiresBothCredentials(t *testing.T) {
	t.Setenv("MEDIA_ENABLED", "true")
	t.Setenv("SPRING_PROFILES_ACTIVE", "test")
	t.Setenv(readEnv, "")
	t.Setenv(purgeEnv, "")
	db := bootstrap.Databases{}
	if err := RegisterPrivacy(http.NewServeMux(), db); !errors.Is(err, support.ErrInvalid) {
		t.Fatalf("missing purge credential: %v", err)
	}
	t.Setenv(purgeEnv, strings.Repeat("p", 43))
	if err := RegisterPrivacy(http.NewServeMux(), db); !errors.Is(err, support.ErrInvalid) {
		t.Fatalf("missing read credential: %v", err)
	}
	t.Setenv(readEnv, strings.Repeat("r", 43))
	t.Setenv(purgeEnv, "")
	if err := registerOwned(http.NewServeMux(), db); !errors.Is(err, support.ErrInvalid) {
		t.Fatalf("missing media purge credential: %v", err)
	}
}

func assetRemotes(t *testing.T, db *testdb.Mock) (support.Remote, support.Remote) {
	t.Helper()
	read, purge := strings.Repeat("r", 43), strings.Repeat("p", 43)
	t.Setenv(readEnv, read)
	t.Setenv(purgeEnv, purge)
	t.Setenv("MEDIA_ENABLED", "false")
	mux := http.NewServeMux()
	if err := RegisterPrivacy(mux, bootstrap.Databases{Demo: db.DB}); err != nil {
		t.Fatal(err)
	}
	remote := func(token string) support.Remote {
		c, err := support.NewClient("https://assets.test", token, false, time.Second, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		c = c.WithTransport(testhttp.Handler(mux.ServeHTTP))
		t.Cleanup(c.Close)
		return c.For(true)
	}
	return remote(read), remote(purge)
}

func requireStatus(t *testing.T, err error, status int) {
	t.Helper()
	var remote *support.RemoteError
	if !errors.As(err, &remote) || remote.Status != status {
		t.Fatalf("expected status %d, got %v", status, err)
	}
}

func TestOwnerProjectionAndResultLimit(t *testing.T) {
	oid := bson.NewObjectID()
	oversized := make([]bson.M, 4097)
	for i := range oversized {
		oversized[i] = bson.M{"_id": i}
	}
	db := testdb.Offline(t,
		testdb.Rows("assets", bson.M{"_id": "a", "title": "tent", "private": "hidden"}, bson.M{"_id": oid}),
		testdb.Rows("assets", oversized...), testdb.Failure(),
	)
	reader, _ := assetRemotes(t, db)
	var rows []bson.M
	lookup := func(id string) error {
		return reader.Post(t.Context(), ByOwner, "assets.read", 1024, 8<<20, OwnerQuery{id}, &rows)
	}
	requireStatus(t, lookup(" "), 400)
	if len(db.Commands) != 0 {
		t.Fatal("blank owner reached database")
	}
	if err := lookup("me"); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0]["id"] != "a" || rows[0]["title"] != "tent" || rows[1]["id"] != oid.Hex() {
		t.Fatal(rows)
	}
	for _, k := range []string{"private", "_id"} {
		if _, ok := rows[0][k]; ok {
			t.Fatalf("unexpected field %s", k)
		}
	}
	cmd := db.Commands[0]
	if cmd.Lookup("filter", "ownerUserId").StringValue() != "me" || cmd.Lookup("limit").AsInt64() != 4097 {
		t.Fatal(cmd)
	}
	requireStatus(t, lookup("me"), 400)
	requireStatus(t, lookup("me"), 503)
}

func TestPurgeUsesCommandCredentialAndSelectedAssetIDs(t *testing.T) {
	db := testdb.Offline(t, testdb.Failure(), testdb.Rows("assets"), testdb.Written(1), testdb.Written(1))
	reader, purge := assetRemotes(t, db)
	ids := support.PurgeIDs{Scope: support.JobScope{Active: new(true)}, IDs: []string{"tent"}}
	ctx := t.Context()
	for _, path := range []string{Media, Records} {
		requireStatus(t, reader.Purge(ctx, path, ids), 401)
		requireStatus(t, purge.Purge(ctx, path, support.PurgeIDs{}), 400)
	}
	if len(db.Commands) != 0 {
		t.Fatal("invalid purge reached database")
	}
	requireStatus(t, purge.Purge(ctx, Media, ids), 503)
	for _, path := range []string{Media, Records} {
		if err := purge.Purge(ctx, path, ids); err != nil {
			t.Fatal(err)
		}
	}
	if err := PurgeRemainingAssetRequests.Run(ctx, purge, nil, "me"); err != nil {
		t.Fatal(err)
	}
	if len(db.Commands) != 4 {
		t.Fatal(db.Commands)
	}
	find, del, update := db.Commands[1], db.Commands[2], db.Commands[3]
	if find.Lookup("projection", "imageUrl").AsInt64() != 1 ||
		find.Lookup("filter", "assetId", "$in", "0").StringValue() != "tent" ||
		del.Lookup("deletes", "0", "q", "assetId", "$in", "0").StringValue() != "tent" ||
		update.Lookup("updates", "0", "u", "$pull", "requests", "userId").StringValue() != "me" {
		t.Fatal(db.Commands)
	}
}
