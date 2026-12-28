package service_test

import (
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/service"
	chat "github.com/fssrepository/myscoutee-backend/go/domain/chat/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestReportSources(t *testing.T) {
	type report = dto.UserReportUserSubmitRequest
	profile := report{SourceType: "profile", TargetUserID: "b", Handle: "Wrong name"}
	direct := report{SourceType: "chat", TargetUserID: "b", ChatID: "direct", MessageID: "m", SourceText: "Wrong text"}
	room := report{SourceType: "chat", TargetUserID: "b", ChatID: "room", MessageID: "m", EventID: "event"}
	event := report{TargetUserID: "b", EventID: "event"}
	member := testdb.Rows("users", bson.M{"userId": "b", "name": "Jo", "profileStatus": "public", "gameSettings": bson.M{"enabled": false}})
	contact := testdb.Rows("chats", bson.M{"id": "direct", "ownerUserId": "a", "memberIds": bson.A{"a", "b"}, "channelType": "contact"})
	eventRoom := testdb.Rows("chats", bson.M{"id": "room", "ownerUserId": "a", "memberIds": bson.A{"a", "b"}, "channelType": "mainEvent", "ownerId": "event"})
	msg := func(id, sender string) bson.D {
		return testdb.Rows("chatMessages", bson.M{"id": "m", "chatId": id, "senderAvatar": bson.M{"id": sender}, "text": "Stored text"})
	}
	organizer := testdb.Rows("events", bson.M{"status": "A", "creatorUserId": "b", "title": "Dinner"})
	empty := testdb.Rows("activityMembers")
	// A matched upsert exposes the exact insert document without publishing a notification.
	saved := testdb.Written(1)
	for _, tc := range []struct {
		name    string
		request report
		replies []bson.D
		want    bool
	}{
		{"profile", profile, []bson.D{member, saved}, true},
		{"self", report{SourceType: "profile", TargetUserID: "a"}, nil, false},
		{"no visible profile", profile, []bson.D{testdb.Rows("users")}, false},
		{"deleted profile", profile, []bson.D{testdb.Rows("users", bson.M{"userId": "b", "name": "Jo", "profileStatus": "deleted"})}, false},
		{"friends only", profile, []bson.D{testdb.Rows("users", bson.M{"userId": "b", "name": "Jo", "profileStatus": "friends only"}), testdb.Rows("userFriendships")}, false},
		{"mixed sources", report{SourceType: "profile", TargetUserID: "b", ChatID: "direct"}, nil, false},
		{"missing event", report{TargetUserID: "b"}, nil, false},
		{"contact message", direct, []bson.D{contact, msg("direct", "b"), saved}, true},
		{"wrong sender", direct, []bson.D{contact, msg("direct", "c")}, false},
		{"no chat access", direct, []bson.D{testdb.Rows("chats")}, false},
		{"missing membership", direct, []bson.D{testdb.Rows("chats", bson.M{"id": "direct", "channelType": "contact", "memberIds": bson.A{"b"}})}, false},
		{"missing message", direct, []bson.D{contact, testdb.Rows("chatMessages")}, false},
		{"event chat without event", report{TargetUserID: "b", SourceType: "chat", ChatID: "room", MessageID: "m"}, []bson.D{eventRoom}, false},
		{"event chat", room, []bson.D{organizer, empty, eventRoom, msg("room", "b"), saved}, true},
		{"unrelated event", room, []bson.D{organizer, empty, testdb.Rows("chats", bson.M{"id": "room", "memberIds": bson.A{"a", "b"}, "eventId": "different"})}, false},
		{"organizer", event, []bson.D{organizer, empty, saved}, true},
		{"unrelated user", event, []bson.D{testdb.Rows("events"), empty}, false},
		{"mismatched member", report{TargetUserID: "b", EventID: "event", MemberEntryID: "wrong"}, []bson.D{organizer, empty}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.replies...)
			svc := service.ModerationSubmission{ReportEvidence: chat.ReportEvidence, Profile: bson.M{"userId": "a", "name": "Reporter", "workspaceGroupId": "office"}}
			svc.Accounts.DB = db.DB
			input := tc.request
			input.Reason, input.Details = "Harassment", "Report details"
			got, err := svc.Report(t.Context(), input)
			if err != nil || got["submitted"] != tc.want || len(db.Commands) != len(tc.replies) {
				t.Fatalf("report=%v err=%v commands=%d, want submitted=%v commands=%d", got, err, len(db.Commands), tc.want, len(tc.replies))
			}
			if !tc.want {
				return
			}
			cmd := db.Commands[len(db.Commands)-1]
			if cmd.Lookup("update").StringValue() != "userReports" || !cmd.Lookup("updates", "0", "upsert").Boolean() {
				t.Fatal("missing report upsert", cmd)
			}
			row := cmd.Lookup("updates", "0", "u", "$setOnInsert").Document()
			if row.Lookup("userId").StringValue() != "a" || row.Lookup("targetUserId").StringValue() != "b" {
				t.Fatal("wrong participants", row)
			}
			if input.EventID == "" {
				if row.Lookup("eventId").Type != 0 || row.Lookup("eventTitle").Type != 0 {
					t.Fatal("unexpected event", row)
				}
			} else if row.Lookup("eventId").StringValue() != "event" || row.Lookup("eventTitle").StringValue() != "Dinner" {
				t.Fatal("lost event context", row)
			}
			switch input.SourceType {
			case "profile":
				filter := db.Commands[0].Lookup("filter").Document()
				if filter.Lookup("userId").StringValue() != "b" || filter.Lookup("workspaceGroupId", "$in", "1").StringValue() != "office" || filter.Lookup("workspaceGroupId", "$in", "0").Type != bson.TypeNull {
					t.Fatal("unscoped profile", filter)
				}
				if row.Lookup("handle").StringValue() != "Jo" || row.Lookup("sourceId").StringValue() != "b" {
					t.Fatal("unverified subject", row)
				}
			case "chat":
				roomFilter := db.Commands[len(db.Commands)-3].Lookup("filter").Document()
				messageFilter := db.Commands[len(db.Commands)-2].Lookup("filter").Document()
				if roomFilter.Lookup("ownerUserId").StringValue() != "a" || roomFilter.Lookup("id").StringValue() != input.ChatID ||
					messageFilter.Lookup("chatId").StringValue() != input.ChatID || messageFilter.Lookup("id").StringValue() != "m" ||
					row.Lookup("sourceText").StringValue() != "Stored text" || row.Lookup("messageId").StringValue() != "m" {
					t.Fatal("unverified evidence", roomFilter, messageFilter, row)
				}
			}
		})
	}
}
