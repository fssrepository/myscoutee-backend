package controller

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestProfileExperiences(t *testing.T) {
	const body = `{"userId":"different","entries":[null,{"_id":"old","type":"School","title":" Class ","extra":"ignored"},{"type":"other","dateTo":"2023"}]}`
	config := testdb.Rows("affinityConfigs")
	running := testdb.Rows("affinityRecomputeTasks", bson.M{"_id": "task", "version": 2, "status": "running", "pendingCounterTracked": true, "reasons": bson.A{"USER_CHANGED"}})
	for _, tc := range []struct {
		name, method, input string
		status              int
		replies             []bson.D
	}{
		{"malformed", "POST", "{", 400, nil},
		{"unavailable", "GET", "", 503, []bson.D{testdb.Failure()}},
		{"no history", "GET", "", 200, []bson.D{testdb.Rows("userExperienceProfiles")}},
		{"legacy id", "GET", "", 200, []bson.D{testdb.Rows("userExperienceProfiles", bson.M{"entries": bson.A{nil, bson.M{"_id": "old", "type": "School", "title": " Class "}}})}},
		{"write failed", "POST", body, 503, []bson.D{testdb.Failure()}},
		{"refresh failed", "POST", body, 503, []bson.D{testdb.Written(1), testdb.Failure()}},
		{"changed during refresh", "POST", body, 200, []bson.D{testdb.Written(1), config, running, testdb.Written(0), running, testdb.Written(1)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.replies...)
			var a account.Accounts
			a.DB = db.DB
			w := httptest.NewRecorder()
			r := httptest.NewRequest(tc.method, "/auth/me/experiences", strings.NewReader(tc.input))
			experiences(w, r, a, &account.Principal{User: bson.M{"userId": "actor"}})
			if w.Code != tc.status || len(db.Commands) != len(tc.replies) {
				t.Fatal(w.Code, db.Commands)
			}
			if tc.status != 200 {
				if w.Body.Len() != 0 {
					t.Fatal(w.Body)
				}
				return
			}
			var result struct {
				UserID  string
				Entries []map[string]string
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.UserID != "actor" || result.Entries == nil {
				t.Fatal(w.Body, err)
			}
			if tc.method == "GET" {
				if db.Commands[0].Lookup("filter", "userId").StringValue() != "actor" {
					t.Fatal(db.Commands)
				}
				if tc.name == "no history" {
					if len(result.Entries) != 0 {
						t.Fatal(result)
					}
					return
				}
				if len(result.Entries) != 1 {
					t.Fatal(result)
				}
			} else {
				if len(result.Entries) != 2 {
					t.Fatal(result)
				}
				second := result.Entries[1]
				if second["type"] != "Workspace" || second["dateTo"] != "2023" || !strings.HasPrefix(second["id"], "exp-") {
					t.Fatal(second)
				}
				write := db.Commands[0].Lookup("updates", "0").Document()
				if !write.Lookup("upsert").Boolean() || write.Lookup("q", "userId").StringValue() != "actor" || write.Lookup("u", "$set", "entries", "1", "id").StringValue() != second["id"] {
					t.Fatal(write)
				}
				task := db.Commands[5].Lookup("updates", "0").Document()
				set := task.Lookup("u", "$set").Document()
				reasons, err := set.Lookup("reasons").Array().Values()
				if err != nil || len(reasons) != 1 || reasons[0].StringValue() != "USER_CHANGED" || task.Lookup("q", "taskKey").StringValue() != "USER:actor" || !set.Lookup("rerunRequested").Boolean() || set.Lookup("workerId").Type != 0 || set.Lookup("leaseUntilIso").Type != 0 {
					t.Fatal(task)
				}
			}
			first := result.Entries[0]
			if first["id"] != "old" || first["title"] != "Class" || first["dateTo"] != "Present" || first["type"] != "School" || first["extra"] != "" {
				t.Fatal(first)
			}
		})
	}
}
