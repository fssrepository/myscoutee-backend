package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/domain/chat/api"
	chats "github.com/fssrepository/myscoutee-base/server/go/domain/chat/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestReviewRequiresCompleteReferencesAndCorrectParticipant(t *testing.T) {
	for i := range 4 {
		args := []string{"reporter", "target", "chat", "message"}
		args[i] = ""
		if m, err := ReportEvidence(t.Context(), nil, bson.M{"userId": args[0]}, args[1], args[2], args[3], ""); m != nil || err != nil {
			t.Fatal(m, err)
		}
		if title, rows, err := Reported(t.Context(), nil, args[0], args[1], args[2], args[3]); title != nil || len(rows) != 0 || err != nil {
			t.Fatal(rows, err)
		}
	}
	room := func(channel string, members ...string) bson.D {
		return testdb.Rows("chats", bson.M{"id": "chat", "ownerId": "e:stage", "channelType": channel, "memberIds": members, "title": "Room"})
	}
	contact := room("contact", "reporter", "target")
	event := room("mainEvent", "target")
	restricted := room("case", "target")
	message := func(id, uid string) bson.D {
		return testdb.Rows("chatMessages", bson.M{"id": id, "senderAvatar": bson.M{"id": uid}, "text": "reported"})
	}
	good := message("message", "target")
	for _, tc := range []struct {
		name, event        string
		steps              []bson.D
		fail, valid, admin bool
	}{
		{"chat failure", "", []bson.D{testdb.Failure()}, true, false, true},
		{"chat missing", "", []bson.D{testdb.Rows("chats")}, false, false, true},
		{"unrelated target", "", []bson.D{room("contact", "reporter")}, false, false, true},
		{"contact with event", "e", []bson.D{contact}, false, false, false},
		{"reporter absent", "", []bson.D{room("contact", "target")}, false, false, false},
		{"event missing", "", []bson.D{event}, false, false, false},
		{"wrong event", "other", []bson.D{event}, false, false, false},
		{"case denied", "e", []bson.D{restricted}, false, false, false},
		{"case failure", "e", []bson.D{restricted, testdb.Failure()}, true, false, false},
		{"message unavailable", "", []bson.D{contact, testdb.Failure()}, true, false, true},
		{"message missing", "", []bson.D{contact, testdb.Rows("chatMessages")}, false, false, true},
		{"anonymous sender", "", []bson.D{contact, testdb.Rows("chatMessages", bson.M{"id": "message"})}, false, false, true},
		{"wrong sender", "", []bson.D{contact, message("message", "someone")}, false, false, true},
		{"contact evidence", "", []bson.D{contact, good}, false, true, true},
		{"event evidence", "e", []bson.D{event, good}, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			profile := bson.M{"userId": "reporter"}
			if tc.name == "case failure" {
				profile["workspaceGroupId"] = "myscoutee-community"
			}
			m, err := ReportEvidence(t.Context(), db.DB, profile, "target", "chat", "message", tc.event)
			if (err != nil) != tc.fail || (m != nil) != tc.valid || len(db.Commands) != len(tc.steps) {
				t.Fatal(m, err, db.Commands)
			}
			if tc.admin {
				db = testdb.Offline(t, tc.steps...)
				title, rows, err := Reported(t.Context(), db.DB, "reporter", "target", "chat", "message")
				if (err != nil) != tc.fail || (len(rows) == 1) != tc.valid || tc.valid && (title != "Room" || rows[0]["text"] != "reported" || rows[0]["senderUserId"] != "target") {
					t.Fatal(title, rows, err)
				}
			}
		})
	}
	db := testdb.Offline(t, contact, message("other", "target"))
	if _, rows, err := Reported(t.Context(), db.DB, "reporter", "target", "chat", "message"); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestCallModerationResolvesExplicitAndLegacyOwners(t *testing.T) {
	event := testdb.Rows("events", bson.M{"creatorUserId": "me"})
	empty := testdb.Rows("events")
	none := testdb.Rows("activityMembers")
	manager := testdb.Rows("activityMembers", bson.M{"role": "Manager", "status": "accepted"})
	for _, tc := range []struct {
		chat          api.Chat
		event, group  string
		allowed, fail bool
		steps         []bson.D
	}{
		{api.Chat{ChannelType: "contact"}, "", "", false, false, nil},
		{api.Chat{ChannelType: "mainEvent", OwnerID: "e"}, "e", "", true, false, []bson.D{event}},
		{api.Chat{ChannelType: "optionalSubEvent", OwnerID: "e:s"}, "e", "", false, true, []bson.D{testdb.Failure()}},
		{api.Chat{ChannelType: "optionalSubEvent", OwnerID: "s"}, "", "", false, false, nil},
		{api.Chat{ChannelType: "groupSubEvent"}, "", "", false, false, nil},
		{api.Chat{ChannelType: "groupSubEvent", OwnerID: "e"}, "e", "", false, false, []bson.D{empty, none}},
		{api.Chat{ChannelType: "groupSubEvent", EventID: "x", GroupID: "g"}, "x", "g", true, false, []bson.D{empty, none, manager}},
		{api.Chat{ChannelType: "groupSubEvent", OwnerID: "e:s:g:1"}, "e", "g:1", true, false, []bson.D{empty, none, manager}},
	} {
		db := testdb.Offline(t, tc.steps...)
		ok, err := CanModerate(t.Context(), db.DB, &tc.chat, bson.M{"userId": "me"})
		if ok != tc.allowed || (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.chat, err, db.Commands)
		}
		if tc.event != "" && db.Commands[0].Lookup("filter", "sourceId").StringValue() != tc.event {
			t.Fatal(db.Commands)
		}
		if tc.group != "" && db.Commands[2].Lookup("filter", "ownerId").StringValue() != tc.group {
			t.Fatal(db.Commands)
		}
	}
}

func TestPendingRosterFailuresAndOwnerParsing(t *testing.T) {
	for _, c := range []api.Chat{{ChannelType: "groupSubEvent"}, {ChannelType: "contact", OwnerID: "e"}} {
		if page, err := Members(t.Context(), nil, &c, nil, "pending", chats.PageQuery{}); page != nil || err != nil {
			t.Fatal(page, err)
		}
	}
	if key := ownerParts(&api.Chat{ChannelType: "groupSubEvent", OwnerID: "::"}); key.event != "" {
		t.Fatal(key)
	}
	if key := ownerParts(&api.Chat{ChannelType: "groupSubEvent", OwnerID: " e : "}); key.event != "e" || key.sub != "" {
		t.Fatal(key)
	}
	if key := ownerParts(&api.Chat{ChannelType: "groupSubEvent", OwnerID: " e : s "}); key.sub != "s" || key.group != "" {
		t.Fatal(key)
	}
	if memberOwner(&api.Chat{OwnerID: " : e : "}) != "event" {
		t.Fatal("empty owner segment")
	}
	distinct := bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{}}}
	for _, steps := range [][]bson.D{{testdb.Failure()}, {distinct, testdb.Failure()}} {
		db := testdb.Offline(t, steps...)
		if page, err := Members(t.Context(), db.DB, &api.Chat{ChannelType: "mainEvent", OwnerID: "e"}, bson.M{"userId": "me"}, "pending", chats.PageQuery{Limit: 2}); err == nil || page != nil {
			t.Fatal(page, err)
		}
	}
}

func TestAttachmentProjectionUsesRevisionGuard(t *testing.T) {
	db := testdb.Offline(t, testdb.Written(1), testdb.Written(1))
	for _, tc := range []struct {
		kind, id string
		revision int64
	}{{"user", "a", 1}, {"asset", " ", 1}, {"event", "e", -1}} {
		if err := ProjectAttachment(t.Context(), db.DB, tc.kind, tc.id, tc.revision, true, ""); err == nil {
			t.Fatal(tc)
		}
	}
	for i, kind := range []string{"event", "asset"} {
		if err := ProjectAttachment(t.Context(), db.DB, kind, "id", 4, i == 1, " blocked "); err != nil {
			t.Fatal(err)
		}
		u := db.Commands[i].Lookup("updates", "0").Document()
		if u.Lookup("arrayFilters", "0", "$or", "1", "attachment.lifecycleRevision", "$lte").AsInt64() != 4 || u.Lookup("q", "attachments", "$elemMatch", "type").StringValue() != kind {
			t.Fatal(u)
		}
		reason := u.Lookup("u", "$set", "attachments.$[attachment].unavailableReason")
		if i == 0 && reason.StringValue() != "blocked" || i == 1 && reason.Type != bson.TypeNull {
			t.Fatal(u)
		}
	}
}
