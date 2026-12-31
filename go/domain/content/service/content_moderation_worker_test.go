package service

import (
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestApprovalWorker(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	(ContentReview{}).Watch(&changes.Changes{}, nil)
	cfg := bson.M{"ruleKey": approvalRule, "enabled": true, "triggerKind": "timed", "timing": bson.M{"mode": "interval", "time": "00:00", "timezone": "UTC", "intervalAmount": 1, "intervalUnit": "minutes"}}
	rule := testdb.Rows("notificationRuleConfigs", cfg)
	saved, fail, empty := modValue(cfg), testdb.Failure(), modRows()
	idle := modRows(bson.M{"ruleKey": approvalRule, "baseGroupId": "g"})
	item := modRows(bson.M{"_id": "a"})
	pending := modState(bson.M{"item": reviewItem("accepted")})
	w := testdb.Written(1)
	for _, tc := range []struct {
		name        string
		steps       []bson.D
		fail, again bool
	}{
		{"registry", []bson.D{fail}, true, false}, {"no rules", []bson.D{empty}, false, false},
		{"queue", []bson.D{rule, fail}, true, false}, {"invalid", []bson.D{rule, modRows(bson.M{"pending": 1})}, true, false},
		{"none", []bson.D{rule, empty, empty}, false, false}, {"items", []bson.D{rule, empty, fail}, true, false},
		{"invalid mutation", []bson.D{rule, modState(bson.M{})}, true, true},
		{"group disabled", []bson.D{idle, empty, item}, false, true},
		{"start", []bson.D{rule, empty, item, fail}, true, true},
		{"approval failed", []bson.D{rule, empty, item, rule, saved, fail, saved}, true, true},
		{"replay", []bson.D{rule, pending, w, w, w, rule, saved, modState(), saved}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			r := ContentReview{DB: db.DB}
			sub := r.approvalSubscription(&jobs.NotificationRuleRegistry{DB: db.DB})
			before := time.Now()
			next, err := sub.Run(t.Context())
			if (err != nil) != tc.fail || next.IsZero() == tc.again || len(db.Commands) != len(tc.steps) || tc.again && (next.Before(before.Add(time.Minute)) || next.After(time.Now().Add(time.Minute))) {
				t.Fatal(next, err, len(db.Commands))
			}
		})
	}
}

func TestApproveDue(t *testing.T) {
	now := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	auto := func(delay any, cats ...string) bson.D {
		return modRows(bson.M{"settings": bson.M{"enabled": true, "autoApprove": true, "delayMinutes": delay, "categories": cats}})
	}
	empty, fail := modRows(), testdb.Failure()
	item := modRows(bson.M{"_id": "group:g", "version": 1})
	for _, tc := range []struct {
		steps []bson.D
		fail  bool
		count int
	}{
		{[]bson.D{auto(nil)}, false, 0}, {[]bson.D{empty, fail}, true, 0},
		{[]bson.D{empty, modRows(bson.M{"version": "bad"})}, true, 0},
		{[]bson.D{empty, item, empty, empty}, true, 0},
		{[]bson.D{empty, item, modState(), modRows(reviewItem("under-review"))}, false, 0},
		{[]bson.D{auto(int64(3), "group"), item, modState(), modRows(bson.M{"commandId": "auto:group:g:1"})}, false, 1},
		{[]bson.D{auto(nil, "group"), empty}, false, 0},
	} {
		db := testdb.Offline(t, tc.steps...)
		got, err := (ContentReview{DB: db.DB}).ApproveDue(t.Context(), "", now)
		if (err != nil) != tc.fail || got != tc.count {
			t.Fatal(got, err, db.Commands)
		}
	}
	db := testdb.Offline(t, auto(int32(10), "feed"), empty)
	if _, err := (ContentReview{DB: db.DB}).ApproveDue(t.Context(), "g", now); err != nil || db.Commands[1].Lookup("filter", "submittedAtIso", "$lte").StringValue() != "2026-01-01T00:50:00Z" {
		t.Fatal(err, db.Commands)
	}
}
