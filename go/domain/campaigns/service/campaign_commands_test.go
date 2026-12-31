package service

import (
	media "github.com/fssrepository/myscoutee-backend/go/domain/media/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	"go.mongodb.org/mongo-driver/v2/bson"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func validCampaign() SaveRequest {
	return SaveRequest{Title: " Title ", Kind: "work", Category: "technology", Description: new(" description "), ImageURLs: []*string{new("/api/media/private?key=private/images/me/upload/photo/large.webp")}, Attachments: []media.DocumentAttachment{{Name: "notes", URL: "/api/media/private?key=private/documents/me/upload/notes", MimeType: new("text/plain"), SizeBytes: 42}}}
}

func TestCampaignSaveRejectsInvalidInputBeforeWriting(t *testing.T) {
	for name, change := range map[string]func(*SaveRequest){
		"blank title": func(q *SaveRequest) { q.Title = " " }, "long title": func(q *SaveRequest) { q.Title = strings.Repeat("x", 121) },
		"missing description": func(q *SaveRequest) { q.Description = nil }, "long description": func(q *SaveRequest) { q.Description = new(strings.Repeat("a", 4001)) },
		"kind": func(q *SaveRequest) { q.Kind = "unknown" }, "category": func(q *SaveRequest) { q.Category = "unknown" },
		"missing list": func(q *SaveRequest) { q.ImageURLs = nil }, "image limit": func(q *SaveRequest) { q.ImageURLs = make([]*string, 5) },
		"empty image": func(q *SaveRequest) { q.ImageURLs = []*string{nil} }, "other owner": func(q *SaveRequest) {
			q.ImageURLs[0] = new("/media/private?key=private/images/other/upload/photo/large.webp")
		},
		"file limit": func(q *SaveRequest) { q.Attachments = make([]media.DocumentAttachment, 11) }, "invalid file": func(q *SaveRequest) { q.Attachments[0].SizeBytes = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			q := validCampaign()
			change(&q)
			if row, code := Save(t.Context(), nil, campaignViewer(), q); code != 400 || row != nil {
				t.Fatal(code, row)
			}
		})
	}
}

func TestCampaignImportHasStableIDAndIndependentCounterReceipt(t *testing.T) {
	q := validCampaign()
	viewer := campaignViewer()
	if code := CreateImported(t.Context(), nil, viewer, q, ""); code != 400 {
		t.Fatal(code)
	}
	if code := CreateImported(t.Context(), nil, viewer, SaveRequest{ID: new("old")}, "id"); code != 400 {
		t.Fatal(code)
	}
	write := testdb.Written(1)
	db := testdb.Offline(t, write, write, write, testdb.DuplicateKey())
	for _, want := range []int{200, 409} {
		if code := CreateImported(t.Context(), db.DB, viewer, q, "import"); code != want {
			t.Fatal(code, db.Commands)
		}
	}
	row := db.Commands[0].Lookup("documents", "0").Document()
	if row.Lookup("_id").StringValue() != "import" || row.Lookup("title").StringValue() != "Title" || row.Lookup("version").AsInt64() != 0 || row.Lookup("status").StringValue() != "draft" || row.Lookup("attachments", "0", "name").StringValue() != "notes" {
		t.Fatal(row)
	}
	if db.Commands[1].Lookup("updates", "0", "u", "$inc", "menuCounters.campaignsDrafts").AsInt64() != 1 || db.Commands[2].Lookup("updates", "0", "q", "counterChange.revision").AsInt64() != 1 {
		t.Fatal(db.Commands)
	}
}

func TestCampaignEditsUseStoredVersionAndKeepPublication(t *testing.T) {
	write, fail := testdb.Written(1), testdb.Failure()
	old := campaignRow("id", "me", "published")
	old["version"] = int64(2)
	old["counterRevision"] = int32(3)
	old["createdAtIso"] = "original"
	saved := testdb.Rows(campaigns, old)
	legacy := testdb.Rows(campaigns, campaignRow("id", "me", "draft"))
	version := new(int64(2))
	owner := testdb.Rows("users", bson.M{"menuCounters": bson.M{"campaignsPublished": 3}})
	for _, tc := range []struct {
		name    string
		version *int64
		code    int
		steps   []bson.D
	}{
		{"missing", nil, 404, []bson.D{testdb.Rows(campaigns)}}, {"foreign", nil, 403, []bson.D{testdb.Rows(campaigns, campaignRow("id", "other", "published"))}},
		{"trashed", nil, 403, []bson.D{testdb.Rows(campaigns, campaignRow("id", "me", "trash"))}},
		{"no revision", nil, 409, []bson.D{saved}}, {"stale", new(int64(1)), 409, []bson.D{saved}},
		{"invalid files", nil, 503, []bson.D{testdb.Rows(campaigns, bson.M{"ownerUserId": "me", "attachments": "bad"})}},
		{"racing edit", version, 409, []bson.D{saved, testdb.Written(0)}},
		{"storage error", version, 503, []bson.D{saved, fail}},
		{"counter error", version, 503, []bson.D{saved, write, fail}},
		{"owner read", version, 503, []bson.D{saved, write, write, write, fail}},
		{"missing owner", nil, 503, []bson.D{legacy, write, write, write, testdb.Rows("users")}},
		{"edit", version, 200, []bson.D{saved, write, write, write, owner}},
		{"create", nil, 200, []bson.D{write, write, write, owner}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := validCampaign()
			q.Version = tc.version
			if tc.name != "create" {
				q.ID = new("id")
			}
			db := testdb.Offline(t, tc.steps...)
			item, code := Save(t.Context(), db.DB, campaignViewer(), q)
			if code != tc.code || len(db.Commands) != len(tc.steps) {
				t.Fatal(code, item, db.Commands)
			}
			if tc.name == "edit" {
				u := db.Commands[1].Lookup("updates", "0").Document()
				if u.Lookup("q", "version").AsInt64() != 2 || u.Lookup("u", "counterChange", "deltas", "campaignsPublished").AsInt64() != 0 || item["version"] != int64(3) || item["createdAtIso"] != "original" || item["status"] != "published" {
					t.Fatal(item, u)
				}
			}
			if tc.name == "create" && (item["id"] == "" || item["status"] != "draft") {
				t.Fatal(item)
			}
		})
	}
}

func TestCampaignStatusChangesMoveCountersOnce(t *testing.T) {
	write := testdb.Written(1)
	for _, tc := range []struct{ old, action, next string }{
		{"draft", "publish", "published"}, {"published", "unpublish", "draft"}, {"trash", "restore", "draft"}, {"draft", "trash", "trash"}, {"trash", "trash", ""}, {"published", "publish", ""}, {"draft", "restore", ""}, {"draft", "unpublish", ""},
	} {
		row := campaignRow("c", "me", tc.old)
		row["counterRevision"] = int64(1)
		db := testdb.Offline(t, testdb.Rows(campaigns, row), write, write, write, testdb.Rows("users", campaignViewer()))
		item, code := Action(t.Context(), db.DB, campaignViewer(), "c", tc.action)
		if tc.next == "" {
			if code != 400 || len(db.Commands) != 1 {
				t.Fatal(tc, code)
			}
			continue
		}
		if code != 200 || item["status"] != tc.next {
			t.Fatal(tc, code, item)
		}
		delta := db.Commands[2].Lookup("updates", "0", "u", "$inc").Document()
		if delta.Lookup("menuCounters."+buckets[tc.old]).AsInt64() != -1 || delta.Lookup("menuCounters."+buckets[tc.next]).AsInt64() != 1 {
			t.Fatal(delta)
		}
	}
	db := testdb.Offline(t, testdb.Rows(campaigns), testdb.Rows(campaigns, campaignRow("c", "other", "published")))
	for _, want := range []int{404, 403} {
		if _, code := Action(t.Context(), db.DB, campaignViewer(), "c", "trash"); code != want {
			t.Fatal(code)
		}
	}
}

func TestCampaignCounterRecovery(t *testing.T) {
	pending := campaignRow("id", "me", "draft")
	pending["counterChange"] = bson.M{"userId": "me", "workspaceGroupId": "space", "sourceKey": "campaign-abc", "revision": int32(1), "deltas": bson.M{"campaignsDrafts": 1}}
	for _, old := range []bson.M{{"counterChange": "invalid"}, {"counterRevision": int64(1), "status": "unknown"}, nil} {
		if code := persist(t.Context(), nil, bson.M{"status": "unknown"}, old); code != 503 {
			t.Fatal(code)
		}
	}
	write := testdb.Written(1)
	db := testdb.Offline(t, write, write, write, write, write)
	if code := persist(t.Context(), db.DB, campaignRow("id", "me", "published"), pending); code != 200 || len(db.Commands) != 5 {
		t.Fatal(code, db.Commands)
	}
	if db.Commands[0].Lookup("update").StringValue() != "users" || db.Commands[2].Lookup("update").StringValue() != campaigns {
		t.Fatal(db.Commands)
	}
	synctest.Test(t, func(t *testing.T) {
		empty := testdb.Rows(campaigns)
		rows := testdb.Rows(campaigns, pending, campaignRow("legacy", "me", "published"))
		db := testdb.Offline(t, testdb.Failure(), empty, rows, write, write, write, write, write, empty, testdb.Rows(campaigns, pending), testdb.Failure(), rows)
		WatchCounters(&changes.Changes{}, db.DB)
		sub := counterSubscription(db.DB)
		if _, err := sub.Run(t.Context()); err == nil {
			t.Fatal("read failure ignored")
		}
		for range 2 {
			if next, err := sub.Run(t.Context()); !next.IsZero() || err != nil {
				t.Fatal(next, err)
			}
		}
		if next, err := sub.Run(t.Context()); time.Until(next) != 10*time.Second || err != nil {
			t.Fatal(next, err, db.Commands)
		}
	})
}
