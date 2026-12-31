package service

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/content/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func reviewItem(status string) bson.M {
	return bson.M{"_id": "group:g", "sourceId": "g", "ownerUserId": "u", "category": "group", "status": status, "version": int64(1)}
}

func TestModerationDecisionValidation(t *testing.T) {
	for _, q := range []dto.Decision{{Status: "invalid"}, {Status: "accepted"}, {Status: "accepted", CommandID: strings.Repeat("x", 101)}, {Status: "accepted", CommandID: "x", Message: strings.Repeat("a", 1001)}} {
		if _, code := (ContentReview{}).Decide(t.Context(), "", "item", q, dto.Reviewer{}); code != 400 {
			t.Fatal(q, code)
		}
	}
	if itemVersion(nil) != 0 {
		t.Fatal("missing version")
	}
	empty, fail, enabled := modRows(), testdb.Failure(), modState()
	item := modRows(reviewItem("under-review"))
	pending := func(cmd string) bson.D { return modState(bson.M{"item": reviewItem("under-review"), "commandId": cmd}) }
	for _, tc := range []struct {
		name, status, mode string
		steps              []bson.D
		want               int
	}{
		{"state", "accepted", "", []bson.D{fail}, 503}, {"item", "accepted", "", []bson.D{empty, empty}, 404},
		{"busy", "accepted", "", []bson.D{pending("other"), item}, 409}, {"resume", "accepted", "", []bson.D{pending("cmd"), item, fail}, 503},
		{"version", "accepted", "", []bson.D{enabled, modRows(bson.M{})}, 409},
		{"disabling", "accepted", "disable", []bson.D{empty, item, fail}, 503}, {"reject", "rejected", "", []bson.D{enabled, item, fail}, 503},
		{"disabled", "rejected", "", []bson.D{empty, item}, 409}, {"enabled", "accepted", "disable", []bson.D{enabled, item}, 409},
		{"category", "accepted", "", []bson.D{enabled, modRows(bson.M{"version": 1})}, 400},
		{"status", "accepted", "", []bson.D{enabled, modRows(reviewItem("unknown"))}, 400},
		{"visible", "rejected", "", []bson.D{enabled, modRows(reviewItem("accepted"))}, 400},
		{"blocked", "rejected", "", []bson.D{enabled, modRows(reviewItem("blocked"))}, 400},
		{"not public", "blocked", "", []bson.D{enabled, item}, 400}, {"queue full", "accepted", "", []bson.D{fullQueue(), item}, 503},
		{"save", "under-review", "", []bson.D{enabled, item, fail}, 503},
		{"retry", "accepted", "", slices.Repeat([]bson.D{enabled, item, testdb.Written(0)}, 10), 409},
		{"duplicate", "accepted", "", []bson.D{enabled, item, testdb.DuplicateKey(), enabled, empty}, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			q := dto.Decision{CommandID: "cmd", ExpectedVersion: 1, Status: tc.status}
			if _, code := (ContentReview{DB: db.DB}).decide(t.Context(), "", "group:g", q, dto.Reviewer{}, tc.mode); code != tc.want || len(db.Commands) != len(tc.steps) {
				t.Fatal(code, len(db.Commands))
			}
		})
	}
}

func TestDecideModeration(t *testing.T) {
	w := testdb.Written(1)
	state := modState(bson.M{"item": bson.M{"_id": "other"}})
	item := reviewItem("rejected")
	item["publiclyVisibleOnce"] = true
	db := testdb.Offline(t, state, modRows(item), w, w, w, w, modState())
	sent := 0
	r := ContentReview{DB: db.DB, Notice: func(_ context.Context, uid string, payload bson.M) int {
		sent++
		if uid != "u" || payload["text"] != "reason" || payload["id"] != "content-moderation:cmd" || payload["adminUserId"] != "admin" {
			t.Fatal(uid, payload)
		}
		return 200
	}}
	q := dto.Decision{Status: "blocked", CommandID: "cmd", ExpectedVersion: 1, Message: " reason "}
	out, code := r.Decide(t.Context(), "", "group:g", q, dto.Reviewer{ID: "admin"})
	if code != 200 || sent != 1 || out["item"].(bson.M)["version"] != int64(2) || out["item"].(bson.M)["status"] != "blocked" {
		t.Fatal(out, code, sent)
	}
	delta := db.Commands[2].Lookup("updates", "0", "u", "$inc").Document()
	if delta.Lookup("counts.group.blocked").Int64() != 1 || delta.Lookup("counts.group.rejected").Int64() != -1 {
		t.Fatal(delta)
	}
	item["commandId"] = "cmd"
	r.DB = testdb.Offline(t, state, modRows(item), testdb.Failure()).DB
	if _, code = r.Decide(t.Context(), "", "group:g", q, dto.Reviewer{}); code != 503 || sent != 1 {
		t.Fatal(code, sent)
	}
}

func TestPublishDecision(t *testing.T) {
	if _, code := (ContentReview{}).publish(t.Context(), "global", nil); code != 503 {
		t.Fatal(code)
	}
	w := testdb.Written(1)
	for _, tc := range []struct {
		owner, command string
		notice         bool
	}{{"u", "cmd", false}, {"", "cmd", true}, {"u", "", true}} {
		r := ContentReview{DB: testdb.Offline(t, w, w).DB}
		if tc.notice {
			r.Notice = func(context.Context, string, bson.M) int { t.Fatal("invalid notification"); return 200 }
		}
		item := reviewItem("rejected")
		item["ownerUserId"], item["commandId"] = tc.owner, tc.command
		if _, code := r.publish(t.Context(), "global", bson.M{"item": item, "message": "reason"}); code != 503 {
			t.Fatal(code)
		}
	}
	for _, category := range []string{"event", "asset"} {
		item := reviewItem("accepted")
		item["category"] = category
		var refreshed string
		refresh := func(_ context.Context, _ *mongo.Database, id string) error { refreshed = id; return nil }
		r := ContentReview{DB: testdb.Offline(t, w, w, w).DB, RefreshAsset: refresh, RefreshEvent: refresh}
		if _, code := r.publish(t.Context(), "global", bson.M{"item": item}); code != 200 || category == "event" && refreshed != "g" || category == "asset" && refreshed != "u" {
			t.Fatal(code, refreshed)
		}
	}
}
