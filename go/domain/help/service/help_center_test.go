package service

import (
	"strconv"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/fssrepository/myscoutee-backend/go/domain/help/config"
	"github.com/fssrepository/myscoutee-backend/go/domain/help/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/domain/help/document"
)

func newHelpCenter(t *testing.T, kind string, replies ...bson.D) (HelpCenter, *testdb.Mock) {
	t.Helper()
	db := testdb.Offline(t, replies...)
	group := "workspace"
	return HelpCenter{DB: db.DB, Languages: config.Documents(), Group: &group, Kind: kind, Actor: "admin", Message: func(key string) string { return key + " {{version}} {{source}}" }}, db
}

func TestCreateGuideRetriesVersionConflictAndAuditsSource(t *testing.T) {
	s, db := newHelpCenter(t, "explanation", testdb.Rows(revisions), testdb.Rows(document.HelpCenterGuideFieldCollection, bson.M{"id": "intro"}),
		testdb.Rows(revisions), testdb.DuplicateKey(), testdb.Rows(revisions, bson.M{"version": 4}), testdb.Written(1), testdb.Written(1),
		testdb.Rows(revisions), testdb.Rows(history))
	var event, recordID string
	s.Record = func(e, id string) { event, recordID = e, id }
	q := dto.RevisionSave{Lang: "hu-HU", ContextKey: " home ", BaseRevisionID: " draft ", Sections: []document.HelpCenterSection{
		{ID: " Intro ", ContentHTML: "<p>First</p>"}, {Title: "Intro", ContentHTML: "Second"}, {Title: "!!!", ContentHTML: "Third"}, {Title: "empty"},
	}}
	state, code := s.Execute(t.Context(), "create", "", q)
	if code != 200 || event != "content.revision.saved" || recordID == "" || len(db.Commands) != 9 || len(state["guideFields"].([]map[string]any)) != 1 {
		t.Fatal(code, event, recordID, len(db.Commands))
	}
	check := db.Commands[0].Lookup("filter").Document()
	if !check.Lookup("isSystem").Boolean() || check.Lookup("$or", "0", "contextKey").StringValue() != "home" || check.Lookup("$or", "1", "_id").StringValue() != "draft" {
		t.Fatal(check)
	}
	doc := db.Commands[5].Lookup("documents", "0").Document()
	if doc.Lookup("_id").ObjectID().Hex() != recordID || doc.Lookup("version").AsInt64() != 5 || doc.Lookup("title").StringValue() != "Explanation revision v5" || doc.Lookup("languageLabel").StringValue() != "Magyar" || doc.Lookup("active").Boolean() {
		t.Fatal(doc)
	}
	for i, id := range []string{"intro", "intro-2", "section-3"} {
		if doc.Lookup("sections", strconv.Itoa(i), "id").StringValue() != id {
			t.Fatal(doc)
		}
	}
	if !doc.Lookup("sections", "3").IsZero() {
		t.Fatal(doc)
	}
	audit := db.Commands[6].Lookup("documents", "0").Document()
	if audit.Lookup("revisionId").StringValue() != recordID || audit.Lookup("message").StringValue() != "admin.help.audit.create.from 5 draft" || audit.Lookup("actorUserId").StringValue() != "admin" {
		t.Fatal(audit)
	}
}

func TestHelpRevisionFailuresStopBeforePublication(t *testing.T) {
	read := testdb.Rows(revisions, bson.M{"_id": "doc", "lang": "en", "active": true})
	empty := testdb.Rows(revisions)
	fail, write := testdb.Failure(), testdb.Written(1)
	guide := dto.RevisionSave{ContextKey: "screen"}
	var blank dto.RevisionSave
	conflicts := []bson.D{}
	for range 5 {
		conflicts = append(conflicts, empty, testdb.DuplicateKey())
	}
	for _, tc := range []struct {
		name, kind, action string
		q                  dto.RevisionSave
		code               int
		steps              []bson.D
	}{
		{"missing context", "explanation", "create", blank, 400, nil},
		{"missing revision", "terms", "activate", blank, 404, []bson.D{empty}},
		{"read failed", "terms", "delete", blank, 500, []bson.D{fail}},
		{"system revision", "terms", "delete", blank, 403, []bson.D{testdb.Rows(revisions, bson.M{"isSystem": true})}},
		{"system context", "explanation", "create", guide, 403, []bson.D{read}},
		{"source unavailable", "terms", "create", dto.RevisionSave{BaseRevisionID: "a"}, 500, []bson.D{fail}},
		{"guide query", "explanation", "create", guide, 500, []bson.D{empty, fail}},
		{"unknown screen", "explanation", "create", guide, 400, []bson.D{empty, testdb.Rows(document.HelpCenterGuideFieldCollection)}},
		{"excessive nesting", "terms", "create", dto.RevisionSave{Sections: []document.HelpCenterSection{{ContentHTML: strings.Repeat("<div>", 520)}}}, 400, nil},
		{"version lookup", "terms", "create", blank, 500, []bson.D{fail}},
		{"insert", "terms", "create", dto.RevisionSave{Title: "custom"}, 500, []bson.D{empty, fail}},
		{"conflict limit", "terms", "create", blank, 500, conflicts},
		{"activation", "terms", "activate", blank, 500, []bson.D{read, fail}},
		{"delete", "terms", "delete", blank, 500, []bson.D{read, fail}},
		{"already deleted", "terms", "delete", blank, 404, []bson.D{read, testdb.Written(0)}},
		{"replacement", "terms", "delete", blank, 500, []bson.D{read, write, fail}},
		{"audit", "terms", "activate", blank, 500, []bson.D{read, write, fail}},
		{"unsupported", "terms", "unknown", blank, 400, []bson.D{read}},
		{"state", "terms", "", blank, 500, []bson.D{fail}},
		{"history", "terms", "", blank, 500, []bson.D{empty, fail}},
		{"system history lookup", "terms", "", blank, 500, []bson.D{empty, testdb.Rows(history, bson.M{"revisionId": "hidden"}), fail}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newHelpCenter(t, tc.kind, tc.steps...)
			s.Record = func(string, string) { t.Fatal("published unsuccessful change") }
			state, status := s.Execute(t.Context(), tc.action, "doc", tc.q)
			if status != tc.code || state != nil || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, state, db.Commands)
			}
		})
	}
}

func TestDeleteRevisionPromotesOnlyWhenActive(t *testing.T) {
	for _, tc := range []struct {
		name        string
		active      bool
		replacement bson.D
	}{
		{"inactive", false, nil}, {"last revision", true, bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: nil}}}, {"restore latest", true, bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: bson.M{"_id": "other"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := []bson.D{testdb.Rows(revisions, bson.M{"_id": "doc", "lang": "de", "active": tc.active}), testdb.Written(1)}
			if tc.active {
				steps = append(steps, tc.replacement)
			}
			s, db := newHelpCenter(t, "privacy", append(steps, testdb.Written(1), testdb.Rows(revisions), testdb.Rows(history))...)
			state, code := s.Execute(t.Context(), "delete", "doc", dto.RevisionSave{})
			if code != 200 || state["activeRevision"] != nil || len(db.Commands) != len(steps)+3 {
				t.Fatal(code, state, len(db.Commands))
			}
			filter := db.Commands[1].Lookup("deletes", "0", "q").Document()
			if filter.Lookup("baseGroupId").Type != bson.TypeNull || filter.Lookup("lang").StringValue() != "de" || !filter.Lookup("isSystem", "$ne").Boolean() {
				t.Fatal(filter)
			}
			if tc.active {
				promote := db.Commands[2]
				if promote.Lookup("sort", "version").AsInt64() != -1 || !promote.Lookup("update", "$set", "active").Boolean() || !promote.Lookup("query", "_id").IsZero() {
					t.Fatal(promote)
				}
			}
		})
	}
}

func TestActivateGuideFiltersSystemHistoryAcrossScreens(t *testing.T) {
	s, db := newHelpCenter(t, "explanation",
		testdb.Rows(revisions, bson.M{"_id": "r", "contextKey": "screen", "lang": "hu"}), testdb.Rows(revisions), testdb.Rows(document.HelpCenterGuideFieldCollection),
		testdb.Written(2), testdb.Written(1),
		testdb.Rows(revisions, bson.M{"_id": "draft"}, bson.M{"_id": "old", "active": false}, bson.M{"_id": "r", "active": true, "contextKey": " screen "}, bson.M{"_id": "older", "active": true}),
		testdb.Rows(history, bson.M{"revisionId": "system"}, bson.M{"revisionId": "r", "actorUserId": " user "}, bson.M{"revisionId": "deleted"}),
		testdb.Rows(revisions, bson.M{"_id": "system"}))
	state, code := s.Execute(t.Context(), "activate", "r", dto.RevisionSave{Lang: "de", ContextKey: "untrusted"})
	if code != 200 {
		t.Fatal(code, db.Commands)
	}
	filter := db.Commands[3].Lookup("updates", "0", "q").Document()
	if filter.Lookup("contextKey").StringValue() != "screen" || filter.Lookup("lang").StringValue() != "hu" || !filter.Lookup("$or", "0", "active").Boolean() || filter.Lookup("$or", "1", "_id").StringValue() != "r" {
		t.Fatal(filter)
	}
	active := state["activeRevision"].(map[string]any)
	trail := state["auditTrail"].([]bson.M)
	if active["id"] != "r" || active["contextKey"] != "screen" || len(trail) != 2 || trail[0]["actorUserId"] != "user" || trail[1]["revisionId"] != "deleted" {
		t.Fatal(state)
	}
}

func TestReadTermsWithKnownHistory(t *testing.T) {
	s, db := newHelpCenter(t, "terms", testdb.Rows(revisions, bson.M{"_id": "r"}), testdb.Rows(history, bson.M{"revisionId": "r"}))
	state, code := s.Execute(t.Context(), "", "", dto.RevisionSave{ContextKey: "ignored"})
	if code != 200 || len(state["auditTrail"].([]bson.M)) != 1 || len(db.Commands) != 2 || !db.Commands[0].Lookup("filter", "contextKey").IsZero() {
		t.Fatal(code, state)
	}
}
