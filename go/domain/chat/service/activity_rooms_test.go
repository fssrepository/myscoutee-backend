package service

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestActivityRoomMembershipHandlesMissingArchivedAndFailedCopies(t *testing.T) {
	owners := []dto.MemberOwner{{Kind: "group", ID: "e:s:g"}}
	fail, write := testdb.Failure(), testdb.Written(1)
	c, _ := chatFixture(t, nil)
	if LeaveActivityRooms(t.Context(), c, nil, "me", "now") != nil || JoinActivityRooms(t.Context(), c, nil, "me") != nil {
		t.Fatal("empty list should be ignored")
	}
	room := roomCopy("chat", "me")
	for _, steps := range [][]bson.D{{fail}, {testdb.Rows("chats", room), fail}} {
		c, _ := chatFixture(t, nil, steps...)
		if err := LeaveActivityRooms(t.Context(), c, owners, "me", "now"); err == nil {
			t.Fatal("expected failure")
		}
	}
	c, _ = chatFixture(t, nil, fail)
	if err := JoinActivityRooms(t.Context(), c, owners, "me"); err == nil {
		t.Fatal("join read failure")
	}
	archived := roomCopy("chat", "me")
	archived["archivedAtIso"] = "old"
	active := roomCopy("chat", "host")
	active["dateIso"] = "2"
	active["lastMessage"] = "current"
	c, db := chatFixture(t, nil, testdb.Rows("chats", archived), write, testdb.Rows("chats", archived, roomCopy("chat", "first"), active, roomCopy("chat", "last")), write, write, testdb.Rows("chats", room))
	for range 3 {
		if err := JoinActivityRooms(t.Context(), c, owners, "me"); err != nil {
			t.Fatal(err)
		}
	}
	if len(db.Commands) != 6 || db.Commands[1].Lookup("updates", "0", "u", "$set", "memberIds", "0").StringValue() != "me" || db.Commands[4].Lookup("updates", "0", "u", "$set", "lastMessage").StringValue() != "current" {
		t.Fatal(db.Commands)
	}
}

func TestMainEventCopiesKeepExistingChatIDAndRevision(t *testing.T) {
	event := bson.M{"sourceId": "e"}
	c, _ := chatFixture(t, nil)
	if err := SyncMainEventChat(t.Context(), c, nil, nil); err != nil {
		t.Fatal(err)
	}
	fail, write := testdb.Failure(), testdb.Written(1)
	for _, steps := range [][]bson.D{{fail}, {testdb.Rows("chats"), fail}, {testdb.Rows("chats", roomCopy("chat", "left")), write, fail}} {
		c, _ := chatFixture(t, nil, steps...)
		if err := SyncMainEventChat(t.Context(), c, event, []string{"me"}); err == nil {
			t.Fatal("expected sync error")
		}
	}
	archived := roomCopy("chat", "gone")
	archived["archivedAtIso"] = "past"
	c, db := chatFixture(t, nil, testdb.Rows("chats", archived), testdb.Rows("chats", archived), write)
	if err := SyncMainEventChat(t.Context(), c, event, nil); err != nil {
		t.Fatal(err)
	}
	if ids, err := SyncPublishedMainEventChat(t.Context(), c, event, []string{"gone", "new", "new"}); err != nil || !slices.Equal(ids, []string{"gone", "new"}) || db.Commands[2].Lookup("updates", "1", "u", "$setOnInsert", "id").StringValue() != "chat" {
		t.Fatal(ids, err, db.Commands)
	}
	rows := []bson.M{}
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "a"} {
		rows = append(rows, roomCopy("chat", id))
	}
	rows[0]["dateIso"] = "1"
	rows[1]["dateIso"] = "2"
	rows[1]["revision"] = int64(0)
	rows[2]["revision"] = int64(3)
	rows[3]["contextEndAtIso"] = "different"
	rows[4]["contextStartAtIso"] = "different"
	rows[5]["archivedAtIso"] = "past"
	c, db = chatFixture(t, nil, testdb.Rows("chats", rows...), write)
	if err := SyncExistingEventChat(t.Context(), c, event, []string{"a", "b", "c", "d", "e"}); err != nil {
		t.Fatal(err)
	}
	updates := db.Commands[1]
	if updates.Lookup("updates", "0", "u", "$set", "revision").AsInt64() != 1 || !updates.Lookup("updates", "2", "u", "$set", "revision").IsZero() || updates.Lookup("updates", "3", "u", "$set", "revision").IsZero() {
		t.Fatal(updates)
	}
}

func TestSystemMessagesRequireLiveRoomsAndStableWelcomeIDs(t *testing.T) {
	c, _ := chatFixture(t, nil)
	if PostSystemMessage(t.Context(), c, "", "text", "") != 200 || PostMemberMessage(t.Context(), c, "e", "member", " ", "") != 200 {
		t.Fatal("blank notices")
	}
	fail := testdb.Failure()
	c, _ = chatFixture(t, nil, fail, testdb.Rows("chats"), testdb.Rows("chats", roomCopy("chat", "me")), fail)
	for _, want := range []int{503, 200, 503} {
		if status := PostSystemMessage(t.Context(), c, "e", "text", ""); status != want {
			t.Fatal(status)
		}
	}
	for _, initial := range []bool{false, true} {
		c, db := chatFixture(t, nil, testdb.Rows("chats", bson.M{"id": "chat", "ownerUserId": "me"}), fail)
		var status int
		if initial {
			status = EnsureInitialSystemMessage(t.Context(), c, "e", "welcome", "")
		} else {
			status = PostMemberMessage(t.Context(), c, "e", "member", "joined", "member-change")
		}
		if status != 503 {
			t.Fatal(status)
		}
		row := db.Commands[1].Lookup("documents", "0").Document()
		if initial && row.Lookup("id").StringValue() != "system:welcome" || !initial && row.Lookup("subjectUserId").StringValue() != "member" {
			t.Fatal(row)
		}
	}
}

func TestEventWithoutParticipantsArchivesRemainingOwner(t *testing.T) {
	c, db := chatFixture(t, nil, testdb.Rows("chats", roomCopy("chat", "left")), chatResult(nil))
	if err := SyncExistingEventChat(t.Context(), c, bson.M{"sourceId": "event"}, nil); err != nil || len(db.Commands) != 2 || db.Commands[1].Lookup("query", "ownerUserId").StringValue() != "left" {
		t.Fatal(err, db.Commands)
	}
}
