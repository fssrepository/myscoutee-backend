package service

import (
	"context"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/api"
	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/dto"
	content "github.com/fssrepository/myscoutee-backend/go/domain/content/service"
	events "github.com/fssrepository/myscoutee-backend/go/domain/events/service"
	notifications "github.com/fssrepository/myscoutee-backend/go/domain/notifications/service"
	store "github.com/fssrepository/myscoutee-base/server/go/common/mongo"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	"github.com/fssrepository/myscoutee-base/server/go/common/util"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	admin "github.com/fssrepository/myscoutee-base/server/go/domain/administration/api"
	telemetry "github.com/fssrepository/myscoutee-base/server/go/domain/administration/service"
	"github.com/fssrepository/myscoutee-base/server/go/domain/chat/document"
)

const reportDenied = "reports.can.only.be.submitted.for.an.event.organizer.or.a.member.you.shared.an.event.with"

type ModerationSubmission struct {
	ReportEvidence func(context.Context, *mongo.Database, bson.M, string, string, string, string) (*document.ChatMessage, error)
	Accounts       base.Accounts
	Profile        bson.M
	Redis          redis.Client
}

func (s ModerationSubmission) actor() string {
	u := s.Profile
	if text(u, "profileStatus") == "onboarding" || text(u, "name") != "" || u["age"] != nil || u["locationCoordinates"] != nil || len(base.ProfileStrings(u["images"])) > 0 {
		return text(u, "userId")
	}
	return ""
}

func submissionResponse(ok bool, message any) bson.M {
	return bson.M{"submitted": ok, "message": message}
}

func (s ModerationSubmission) submitted(ctx context.Context, user, id string, report bool) (bson.M, error) {
	if err := notifications.ModerationSubmitted(ctx, s.Accounts.Roles(), report, id); err != nil {
		return nil, err
	}
	key := "feedback.submitted"
	if report {
		key = "report.submitted"
	}
	telemetry.Record(ctx, s.Redis, s.Accounts.Demo, nil, admin.AdminTelemetryEvent{EventKey: key, Domain: "moderation", EntityID: id, ActorUserID: user})
	return submissionResponse(true, nil), nil
}

func (s ModerationSubmission) Feedback(ctx context.Context, r dto.UserFeedbackSubmitRequest) (bson.M, error) {
	user := s.actor()
	if user == "" {
		return submissionResponse(false, "account.feedback.error"), nil
	}
	trim := strings.TrimSpace
	id, err := content.SubmitFeedback(ctx, s.Accounts.DB, user, trim(r.Category), trim(r.Subject), trim(r.Details))
	if err != nil {
		return nil, err
	}
	return s.submitted(ctx, user, id, false)
}

// Use the same workspace boundary as the profile popup. The report only
// needs the subject's identity, not their experiences or impressions.
func (s ModerationSubmission) reportProfile(ctx context.Context, target string) (string, error) {
	fields := bson.M{"userId": 1, "name": 1, "status": 1, "profileStatus": 1, "deletedAtIso": 1, "operator": 1}
	row, err := store.One[bson.M](s.Accounts.DB.Collection("users").FindOne(ctx, contactProfileFilter(s.Profile, target),
		options.FindOne().SetProjection(fields)))
	if err != nil || row == nil || text(*row, "deletedAtIso") != "" || !api.ActivityRateVisible(*row) {
		return "", err
	}
	if base.ProfileStatus(text(*row, "status"), text(*row, "profileStatus")) == "friends only" {
		friend, err := (base.FriendshipFacts{DB: s.Accounts.DB}).PairExists(ctx, target, s.actor())
		if err != nil || !friend {
			return "", err
		}
	}
	return text(*row, "name"), nil
}

func (s ModerationSubmission) Report(ctx context.Context, r dto.UserReportUserSubmitRequest) (bson.M, error) {
	user := s.actor()
	if user == "" {
		return submissionResponse(false, "account.report.error"), nil
	}
	trim := strings.TrimSpace
	target, event := trim(r.TargetUserID), trim(r.EventID)
	if target == "" || target == user {
		return submissionResponse(false, "account.report.error"), nil
	}
	db := s.Accounts.DB
	source, sourceID, sourceText := trim(r.SourceType), trim(r.SourceID), trim(r.SourceText)
	chatID, messageID, asset := trim(r.ChatID), trim(r.MessageID), trim(r.AssetID)
	handle := trim(r.Handle)
	var entry string
	var record bson.M
	switch {
	case source == "profile":
		if event != "" || chatID != "" || messageID != "" || asset != "" || trim(r.MemberEntryID) != "" || (sourceID != "" && sourceID != target) {
			return submissionResponse(false, "account.report.error"), nil
		}
		name, err := s.reportProfile(ctx, target)
		if err != nil {
			return nil, err
		}
		if name == "" {
			return submissionResponse(false, "account.report.error"), nil
		}
		handle, sourceID, sourceText = name, target, ""
	case event != "":
		var err error
		record, err = events.ReportEvent(ctx, db, event)
		if err != nil {
			return nil, err
		}
		members, err := events.ReportMembers(ctx, db, event, user, target)
		if err != nil {
			return nil, err
		}
		_, joined := members[user]
		var accepted bool
		entry, accepted = members[target]
		if (!joined || !accepted) && !events.ReportOrganizer(record, target) || trim(r.MemberEntryID) != "" && trim(r.MemberEntryID) != entry {
			return submissionResponse(false, reportDenied), nil
		}
	case source != "chat" || trim(r.MemberEntryID) != "":
		return submissionResponse(false, reportDenied), nil
	}
	if chatID != "" || strings.EqualFold(source, "chat") {
		message, err := s.ReportEvidence(ctx, db, s.Profile, target, chatID, messageID, event)
		if err != nil {
			return nil, err
		}
		if message == nil {
			return submissionResponse(false, "account.report.chat.visibility"), nil
		}
		source, chatID, messageID = "chat", trim(message.ChatID), trim(message.ID)
		sourceID, sourceText = messageID, trim(message.Text)
	}
	reason, details := trim(r.Reason), trim(r.Details)
	identity := strings.Join([]string{user, target, event, reason, details, strings.ToLower(source), sourceID, chatID, messageID, asset}, "|")
	key := "user-report:" + util.NameUUID(identity)
	draft := bson.M{"targetUserId": target, "handle": handle, "reason": reason, "details": details}
	if event != "" {
		draft["eventId"] = event
		if title := util.FirstNonBlank(text(record, "title"), r.EventTitle); title != "" {
			draft["eventTitle"] = title
		}
		if date := util.FirstNonBlank(text(record, "startAtIso"), r.EventStartAtISO); date != "" {
			draft["eventStartAtIso"] = date
		}
	}
	for k, v := range map[string]string{"memberEntryId": entry, "sourceType": source, "sourceId": sourceID, "sourceText": sourceText, "chatId": chatID, "messageId": messageID, "assetId": asset, "assetType": trim(r.AssetType)} {
		if v != "" {
			draft[k] = v
		}
	}
	id, err := content.SubmitReport(ctx, db, user, key, draft)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return submissionResponse(true, "account.report.duplicate"), nil
	}
	return s.submitted(ctx, user, id, true)
}
