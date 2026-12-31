package service

import (
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	accounts "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func accountResult(value bson.M) bson.D {
	return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: value}}
}
func accountRows(rows ...bson.M) bson.D { return testdb.Rows("users", rows...) }
func pendingCursor(collection string) bson.D {
	return bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(7), "ns": "test." + collection, "firstBatch": bson.A{}}}}
}

func TestAccountInactivity(t *testing.T) {
	now := time.Date(2026, 1, 16, 0, 0, 0, 0, time.UTC)
	apply := AccountInactivity(nil)
	unknown, err := apply(t.Context(), nil, false, "", 10, now)
	if err != nil || unknown.DetailKey != "missing" {
		t.Fatal(unknown, err)
	}
	fail, none, profile := testdb.Failure(), accountRows(), accountRows(bson.M{"userId": "u"})
	device := func(at string) bson.D {
		return accountRows(bson.M{"devices": bson.A{bson.M{"lastSeenAtIso": at, "lastRegisteredAtIso": "2025-01-01T00:00:00Z"}}})
	}
	for _, tc := range []struct {
		name, detail string
		steps        []bson.D
	}{
		{"unknown", "missing", []bson.D{none}}, {"deleted", "missing", []bson.D{accountRows(bson.M{"status": "D"})}},
		{"deleted profile", "missing", []bson.D{accountRows(bson.M{"profileStatus": "deleted"})}},
		{"lookup", "", []bson.D{fail}}, {"sessions", "", []bson.D{profile, fail}},
		{"cursor", "", []bson.D{profile, pendingCursor("actions"), fail, testdb.Written(1)}},
		{"inactive", "inactive", []bson.D{accountRows(bson.M{"profileStatus": "inactive"}), none}},
		{"inactive status", "inactive", []bson.D{accountRows(bson.M{"status": "I"}), none}},
		{"recent", "active", []bson.D{device("2026-01-07T00:00:00Z"), testdb.Rows("actions", bson.M{"createdDate": "2026-01-12T00:00:00Z"})}},
		{"update failed", "", []bson.D{profile, none, fail}},
		{"at threshold", "deactivated", []bson.D{device("2026-01-06T00:00:00Z"), none, accountResult(bson.M{"status": "I"})}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			got, err := apply(t.Context(), db.DB, false, "u", 10, now)
			if (err == nil) != (tc.detail != "") || err == nil && got.DetailKey != tc.detail {
				t.Fatal(got, err)
			}
			if tc.detail == "active" && (got.NextDue == nil || got.NextDue.Day() != 22 || db.Commands[1].Lookup("filter", "createdDate", "$gte").StringValue() != "2026-01-06") {
				t.Fatal(got, db.Commands)
			}
			if tc.detail == "deactivated" && db.Commands[2].Lookup("update", "$set", "profileStatus").StringValue() != "inactive" {
				t.Fatal(db.Commands)
			}
		})
	}
}

func TestModerateProfile(t *testing.T) {
	blocked := bson.M{"profileStatus": "blocked"}
	write := accountResult(bson.M{"_id": "u"})
	for _, tc := range []struct {
		profile       bson.M
		block, notice bool
		reply         bson.D
		want          int
		status        string
	}{
		{blocked, true, false, nil, 200, ""},
		{bson.M{"profileSupportWork": make(bson.A, 100)}, true, true, nil, 503, ""},
		{nil, true, false, testdb.Failure(), 503, "blocked"},
		{nil, true, true, accountResult(nil), 409, "blocked"},
		{bson.M{"profileSupportWork": bson.A{}}, true, true, write, 200, "blocked"},
		{blocked, false, false, write, 200, "public"},
		{bson.M{"profileStatus": "blocked", "previousProfileStatus": "blocked"}, false, false, write, 200, "public"},
		{bson.M{"profileStatus": "blocked", "previousProfileStatus": "friends only"}, false, false, write, 200, "friends only"},
	} {
		var a accounts.Accounts
		db := testdb.Offline(t, tc.reply)
		a.DB = db.DB
		var notice bson.M
		if tc.notice {
			notice = bson.M{"message": "support"}
		}
		changed, code := ModerateProfile(t.Context(), a, tc.profile, tc.block, notice, nil)
		if code != tc.want || changed != (tc.status != "" && code == 200) {
			t.Fatal(code, changed, tc)
		}
		if tc.status == "" {
			if len(db.Commands) != 0 {
				t.Fatal(db.Commands)
			}
			continue
		}
		update := db.Commands[0].Lookup("update").Document()
		if update.Lookup("$set", "profileStatus").StringValue() != tc.status {
			t.Fatal(update)
		}
		if tc.notice {
			if tc.profile["profileSupportWork"] == nil {
				if update.Lookup("$set", "profileSupportWork", "0", "id").StringValue() != notice["id"] {
					t.Fatal(update)
				}
			} else if update.Lookup("$push", "profileSupportWork", "id").StringValue() != notice["id"] || db.Commands[0].Lookup("query", "profileSupportWork.99", "$exists").Boolean() {
				t.Fatal(db.Commands)
			}
		}
	}
}
