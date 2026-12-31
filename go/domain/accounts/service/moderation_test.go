package service

import (
	"context"
	"errors"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"github.com/fssrepository/myscoutee-base/server/go/domain/chat/document"
	"github.com/fssrepository/myscoutee-base/server/go/domain/platform/config"
	platform "github.com/fssrepository/myscoutee-base/server/go/domain/platform/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func offlineAccounts(t *testing.T, db *testdb.Mock) base.Accounts {
	settings := testdb.Offline(t, testdb.Rows("appSettings", bson.M{"adminEmails": bson.A{"admin@example.org"}, "adminAccessEnabled": true}))
	a := base.Accounts{Config: &config.Runtime{}, Settings: platform.NewSettings(t.Context(), settings.DB, nil)}
	a.DB = db.DB
	return a
}

func TestModerationFeedback(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	s := ModerationSubmission{}
	req := dto.UserFeedbackSubmitRequest{Subject: " Issue "}
	if out, err := s.Feedback(t.Context(), req); err != nil || out["message"] != "account.feedback.error" {
		t.Fatal(out, err)
	}
	if out, err := s.Report(t.Context(), dto.UserReportUserSubmitRequest{}); err != nil || out["message"] != "account.report.error" {
		t.Fatal(out, err)
	}
	for _, profile := range []bson.M{{"age": 20}, {"images": bson.A{"img"}}, {"locationCoordinates": bson.A{}}, {"profileStatus": "onboarding"}} {
		profile["userId"] = "a"
		s.Profile = profile
		if s.actor() != "a" {
			t.Fatal(profile)
		}
	}
	w, fail := testdb.Written(1), testdb.Failure()
	for i, steps := range [][]bson.D{{fail}, {w, fail}, {w, accountRows()}} {
		db := testdb.Offline(t, steps...)
		s.Accounts = offlineAccounts(t, db)
		out, err := s.Feedback(t.Context(), req)
		if (err == nil) != (i == 2) || err == nil && out["submitted"] != true || db.Commands[0].Lookup("documents", "0", "subject").StringValue() != "Issue" {
			t.Fatal(out, err)
		}
	}
}

func TestModerationReport(t *testing.T) {
	t.Setenv("ADMIN_STATS_ENABLED", "false")
	type request = dto.UserReportUserSubmitRequest
	s := ModerationSubmission{Profile: bson.M{"userId": "a", "age": 20}}
	s.ReportEvidence = func(context.Context, *mongo.Database, bson.M, string, string, string, string) (*document.ChatMessage, error) {
		return nil, errors.New("evidence unavailable")
	}
	for _, req := range []request{{EventID: "e"}, {MessageID: "m"}, {AssetID: "asset"}, {MemberEntryID: "id"}, {SourceID: "other"}, {}} {
		if req != (request{}) {
			req.TargetUserID = "b"
		}
		req.SourceType = "profile"
		if got, err := s.Report(t.Context(), req); err != nil || got["message"] != "account.report.error" {
			t.Fatal(req, got, err)
		}
	}
	profile := request{SourceType: "profile", TargetUserID: "b", SourceID: "b"}
	event := request{EventID: "e", TargetUserID: "b", MemberEntryID: "entry", EventStartAtISO: "2026-03-01"}
	friend := accountRows(bson.M{"userId": "b", "name": "B", "profileStatus": "friends only"})
	pair := accountRows(bson.M{"_id": "a|b"})
	fail, empty := testdb.Failure(), accountRows()
	for _, tc := range []struct {
		req   request
		steps []bson.D
	}{
		{profile, []bson.D{fail}}, {profile, []bson.D{friend, fail}}, {profile, []bson.D{friend, pair, fail}},
		{event, []bson.D{fail}}, {event, []bson.D{empty, fail}}, {request{TargetUserID: "b", SourceType: "chat"}, nil},
	} {
		s.Accounts = offlineAccounts(t, testdb.Offline(t, tc.steps...))
		if _, err := s.Report(t.Context(), tc.req); err == nil {
			t.Fatal(tc)
		}
	}
	actor := bson.M{"userId": "a", "status": "accepted"}
	for _, tc := range []struct {
		req     request
		steps   []bson.D
		message string
	}{
		{profile, []bson.D{accountRows(bson.M{"deletedAtIso": "gone"})}, "account.report.error"},
		{event, []bson.D{empty, accountRows(actor)}, reportDenied},
	} {
		s.Accounts = offlineAccounts(t, testdb.Offline(t, tc.steps...))
		if out, err := s.Report(t.Context(), tc.req); err != nil || out["message"] != tc.message {
			t.Fatal(out, err)
		}
	}
	inserted := append(testdb.Written(1), bson.E{Key: "upserted", Value: bson.A{bson.M{"index": 0, "_id": "report"}}})
	members := accountRows(actor, bson.M{"userId": "b", "status": "accepted", "syncKey": "entry"})
	db := testdb.Offline(t, empty, members, inserted, empty)
	s.Accounts = offlineAccounts(t, db)
	out, err := s.Report(t.Context(), event)
	if err != nil || out["submitted"] != true || out["message"] != nil || db.Commands[2].Lookup("updates", "0", "u", "$setOnInsert", "eventStartAtIso").StringValue() != event.EventStartAtISO {
		t.Fatal(out, err, db.Commands)
	}
}
