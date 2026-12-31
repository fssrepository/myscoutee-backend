package service

import (
	"strings"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/content/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestCreateShareToken(t *testing.T) {
	type request = dto.ShareTokenCreateRequest
	for _, req := range []request{{Kind: "event"}, {EntityID: "e", Kind: "other"}} {
		if token, err := CreateToken(t.Context(), nil, req); err != nil || token != "" {
			t.Fatal(token, err)
		}
	}
	for _, kind := range []string{"event", "asset", "adminHelp"} {
		req := request{Kind: kind, EntityID: " e ", OwnerUserID: " u "}
		db := testdb.Offline(t, testdb.Written(1), testdb.Failure())
		token, err := CreateToken(t.Context(), db.DB, req)
		if err != nil || !strings.HasPrefix(token, "myscoutee:token:") {
			t.Fatal(token, err)
		}
		row := db.Commands[0].Lookup("documents", "0").Document()
		start, e1 := time.Parse(time.RFC3339Nano, row.Lookup("createdAtIso").StringValue())
		end, e2 := time.Parse(time.RFC3339Nano, row.Lookup("expiresAtIso").StringValue())
		if e1 != nil || e2 != nil || end.Sub(start) != 24*time.Hour || row.Lookup("entityId").StringValue() != "e" || row.Lookup("token").StringValue() != token || row.Lookup("kind").StringValue() != kind {
			t.Fatal(row)
		}
		if token, err := CreateToken(t.Context(), db.DB, req); err == nil || token != "" {
			t.Fatal(token, err)
		}
	}
}

func TestResolveShareToken(t *testing.T) {
	if got, err := ResolveToken(t.Context(), nil, " "); got != nil || err != nil {
		t.Fatal(got, err)
	}
	const future = "2099-01-01T00:00:00Z"
	saved := func(kind, id, expiry string) bson.D {
		return testdb.Rows("shareTokens", bson.M{"kind": kind, "entityId": id, "expiresAtIso": expiry, "ownerUserId": "me"})
	}
	fail, empty := testdb.Failure(), testdb.Rows("shareTokens")
	asset := saved("asset", "a", future)
	for _, tc := range []struct {
		name         string
		steps        []bson.D
		fail         bool
		id, subtitle string
	}{
		{"read failure", []bson.D{fail}, true, "", ""}, {"missing", []bson.D{empty}, false, "", ""},
		{"invalid expiry", []bson.D{saved("event", "e", "")}, false, "", ""},
		{"expired", []bson.D{saved("event", "e", "2000-01-01T00:00:00Z")}, false, "", ""},
		{"unknown", []bson.D{saved("bad", "e", future)}, false, "", ""},
		{"missing id", []bson.D{saved("asset", "", future)}, false, "", ""},
		{"help", []bson.D{saved("adminHelp", "/view", future)}, false, "/view", "MyScoutee support session"},
		{"asset failure", []bson.D{asset, fail}, true, "", ""}, {"missing asset", []bson.D{asset, empty, empty}, false, "", ""},
		{"asset", []bson.D{asset, testdb.Rows("assets", bson.M{"type": "Transport", "city": "Berlin", "assetId": "asset"})}, false, "asset", "Transport - Berlin"},
		{"no city", []bson.D{asset, testdb.Rows("assets", bson.M{"type": "Supplies"})}, false, "a", "Supplies"},
		{"event", []bson.D{saved("event", "e", future), testdb.Rows("events", bson.M{"sourceId": "s", "timeframe": "today"})}, false, "s", "today"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			out, err := ResolveToken(t.Context(), db.DB, " token ")
			if (err != nil) != tc.fail || (out == nil) != (tc.id == "") || out != nil && (out["entityId"] != tc.id || out["subtitle"] != tc.subtitle) || db.Commands[0].Lookup("filter", "token").StringValue() != "token" {
				t.Fatal(out, err)
			}
		})
	}
}
