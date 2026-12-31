package service

import (
	"slices"
	"testing"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestVisibleEventDetail(t *testing.T) {
	ctx := t.Context()
	u := bson.M{"userId": "u"}
	none, fail := eventRows(), testdb.Failure()
	host := eventRows(bson.M{"sourceId": "e", "creatorUserId": "u", "ownerUserId": "u", "capacityTotal": 2, "acceptedMembers": 2})
	e := eventRows(bson.M{"sourceId": "e", "creatorUserId": "c"})
	friends := eventRows(bson.M{"sourceId": "e", "creatorUserId": "c", "visibility": "Friends only"})
	row := func(state, role string) bson.D {
		return eventRows(bson.M{"userId": "u", "role": role, "status": state})
	}
	for _, tc := range []struct {
		name, id      string
		viewer        bson.M
		steps         []bson.D
		fail, visible bool
	}{
		{"anonymous", "e", nil, nil, false, false}, {"empty", " ", u, nil, false, false}, {"lookup", "e", u, []bson.D{fail}, true, false},
		{"gone", "e", u, []bson.D{none}, false, false}, {"workspace", "e", u, []bson.D{eventRows(bson.M{"workspaceGroupId": "different"})}, false, false},
		{"creator", "e", u, []bson.D{host}, false, true}, {"snapshot", "e", u, []bson.D{e, fail}, true, false},
		{"admin", "e", u, []bson.D{e, none, row("accepted", "Admin")}, false, true}, {"member", "e", u, []bson.D{e, none, row("accepted", "Member")}, false, true},
		{"hidden lookup", "e", u, []bson.D{e, none, none, fail}, true, false}, {"hidden", "e", u, []bson.D{e, none, none, e}, false, false},
		{"pending", "e", u, []bson.D{e, none, row("pending", "Member"), none}, false, true}, {"invited", "e", u, []bson.D{e, none, row("I", "Member"), none}, false, true},
		{"friend error", "e", u, []bson.D{friends, none, none, none, fail}, true, false},
		{"not friend", "e", u, []bson.D{friends, none, none, none, none}, false, false},
		{"friend", "e", u, []bson.D{friends, none, none, none, e}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			detail, err := LoadEventDetail(ctx, db.DB, tc.viewer, tc.id)
			if (err != nil) != tc.fail || (detail != nil) != tc.visible || len(db.Commands) != len(tc.steps) {
				t.Fatal(detail, err, len(db.Commands))
			}
		})
	}
	for _, r := range []bson.M{{"generated": true}, {"eventType": "slot"}, {"parentEventId": "p"}, {"eventType": "Tournament-room"}, {"status": "T"}, {"visibility": "Invitation only"}} {
		db := testdb.Offline(t, eventRows(r), none, none)
		if detail, err := VisibleDetail(ctx, db.DB, u, "e"); err != nil || detail != nil {
			t.Fatal(detail, err)
		}
	}
	db := testdb.Offline(t, eventRows(bson.M{"sourceId": "e", "pricing": bson.M{}, "sourceLink": "url", "blindMode": "blind"}, bson.M{}), none, none)
	if detail, err := VisibleDetail(ctx, db.DB, u, "e"); err != nil || detail["sourceLink"] != "url" {
		t.Fatal(detail, err)
	}
	db = testdb.Offline(t, fail, none, eventRows(bson.M{"slotsEnabled": true}), eventRows(bson.M{"slotsEnabled": true, "generated": true, "capacityTotal": 1, "full": true}))
	if _, err := ModerationDetail(ctx, db.DB, "e", "u"); err == nil {
		t.Fatal("lookup")
	}
	if d, err := ModerationDetail(ctx, db.DB, "e", "u"); err != nil || d != nil {
		t.Fatal(d, err)
	}
	for range 2 {
		if d, err := ModerationDetail(ctx, db.DB, "e", "u"); err != nil || d == nil {
			t.Fatal(d, err)
		}
	}
}

func TestMainEventRuntime(t *testing.T) {
	none, ok, fail := eventRows(), testdb.Written(1), testdb.Failure()
	for _, tc := range []struct {
		row  bson.M
		want bool
	}{
		{bson.M{"generated": true}, false}, {bson.M{"status": "I"}, false}, {bson.M{"slotsEnabled": true, "slotTemplates": bson.A{bson.M{}}}, false},
		{bson.M{"slotsEnabled": true, "slotTemplates": bson.A{"bad", bson.M{"closed": true}}}, true},
		{bson.M{"subEventsEnabled": true, "subEvents": bson.A{bson.M{}}}, false}, {bson.M{"subEventsEnabled": true}, true},
	} {
		if mainRuntimeOwner(tc.row) != tc.want {
			t.Fatal(tc)
		}
	}
	normal, deleted := bson.M{"sourceId": "e"}, bson.M{"sourceId": "e", "status": "D"}
	current := eventRows(bson.M{"status": "A", "recordId": "id", "syncKey": "k", "ownerId": "e", "createdDate": "then"})
	for _, tc := range []struct {
		name      string
		row       bson.M
		scheduled bool
		steps     []bson.D
		fail      bool
	}{
		{"read", normal, false, []bson.D{fail}, true}, {"none", deleted, false, []bson.D{none}, false},
		{"already", deleted, false, []bson.D{eventRows(bson.M{"status": "D"})}, false}, {"retire", deleted, false, []bson.D{current, ok}, false},
		{"same", normal, false, []bson.D{current}, false}, {"changed", bson.M{"sourceId": "e", "title": "new"}, false, []bson.D{current, ok}, false},
		{"missing key", normal, false, []bson.D{eventRows(bson.M{"recordId": "id"}), ok}, false},
		{"manual", normal, false, []bson.D{none, ok}, false}, {"scheduled", normal, true, []bson.D{none, ok}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			if err := syncMainRuntime(t.Context(), db.DB, tc.row, "now", "actor", tc.scheduled); (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
			if tc.scheduled && db.Commands[1].Lookup("updates", "0", "u", "$set", "syncKey").StringValue() != "scheduler:main-event-runtime:e" {
				t.Fatal(db.Commands)
			}
		})
	}
}

func TestParticipantSlots(t *testing.T) {
	ctx := t.Context()
	type item = shared.SubEventItem
	slots := func() []dto.EventSubEventsSlot {
		return []dto.EventSubEventsSlot{
			{ID: "direct"}, {ID: "manual", SubEventItems: []item{{ID: new("runtime")}}},
			{ID: "partial", SubEventItems: []item{{}, {ID: new("missing")}}},
			{ID: "omit", SubEventItems: []item{{ID: new("missing")}}},
			{ID: "group", SubEventItems: []item{{ID: new("g"), GroupsCount: new(int32(1))}, {}}},
			{ID: "score", SubEventItems: []item{{ID: new("s"), GroupsCount: new(int32(0)), TournamentLeaderboardType: new("score")}, {}}},
			{ID: "fifa", SubEventItems: []item{{ID: new("f"), TournamentLeaderboardType: new("Fifa")}, {}}},
			{ID: "plain", SubEventItems: []item{{ID: new("p"), RuntimeKind: new("OTHER"), TournamentLeaderboardType: new("plain")}, {}}},
		}
	}
	if hasMainEvent(slots()) {
		t.Fatal("unexpected main")
	}
	if states, err := stageStates(ctx, nil, []dto.EventSubEventsSlot{{SubEventItems: []item{{}}}}); err != nil || len(states) != 0 {
		t.Fatal(states, err)
	}
	fail := testdb.Failure()
	runtime := eventRows(bson.M{"_id": "r", "ownerId": "manual", "subEventId": "runtime"}, bson.M{"ownerId": "other"})
	states, err := stageStates(ctx, testdb.Offline(t, runtime).DB, slots())
	if err != nil || states[[2]string{"manual", "runtime"}] == nil {
		t.Fatal(states, err)
	}
	if _, err = participantSlots(ctx, testdb.Offline(t, fail).DB, slots(), "u", states); err == nil {
		t.Fatal("groups")
	}
	db := testdb.Offline(t)
	db.Respond = func(_ string, cmd bson.M) bson.D {
		if cmd["find"] == "activitySubEventGroups" {
			return eventRows(bson.M{"ownerId": "r", "groupId": "room"})
		}
		switch cmd["filter"].(bson.M)["ownerType"] {
		case "event":
			return eventRows(bson.M{"ownerId": "direct"})
		case "group":
			return eventRows(bson.M{"ownerId": "room"})
		default:
			return eventRows(bson.M{"ownerId": "partial:subevent-1"}, bson.M{"ownerId": "g"}, bson.M{"ownerId": "s"}, bson.M{"ownerId": "f"}, bson.M{"ownerId": "p"})
		}
	}
	got, err := participantSlots(ctx, db.DB, slots(), "u", states)
	if err != nil || len(got) != 7 || got[1].ID != "manual" || len(got[2].SubEventItems) != 1 || len(got[3].SubEventItems) != 2 || len(got[6].SubEventItems) != 1 {
		t.Fatal(got, err)
	}
}

func TestParticipantSlotsScopedGroup(t *testing.T) {
	slots := []dto.EventSubEventsSlot{
		{ID: "early", SubEventItems: []shared.SubEventItem{{ID: new("heat"), GroupsCount: new(int32(1))}}},
		{ID: "late", SubEventItems: []shared.SubEventItem{{ID: new("heat"), GroupsCount: new(int32(1))}}},
	}
	db := testdb.Offline(t)
	db.Respond = func(_ string, cmd bson.M) bson.D {
		filter := cmd["filter"].(bson.M)
		if filter["ownerType"] == "group" {
			ids := filter["ownerId"].(bson.M)["$in"].(bson.A)
			id := groupOwner("late", "heat", "heat:group:1")
			if slices.Contains(ids, any(id)) {
				return eventRows(bson.M{"ownerId": id})
			}
		}
		return eventRows()
	}
	got, err := participantSlots(t.Context(), db.DB, slots, "viewer", nil)
	if err != nil || len(got) != 1 || got[0].ID != "late" {
		t.Fatal(got, err)
	}
}

func TestLoadSubEvents(t *testing.T) {
	ctx := t.Context()
	u := bson.M{"userId": "u"}
	none, fail := eventRows(), testdb.Failure()
	main := eventRows(bson.M{"sourceId": "e"})
	const start = "2099-01-01T10:00:00Z"
	const end = "2099-01-01T11:00:00Z"
	runtime := eventRows(bson.M{"recordId": "r", "startAtIso": start, "endAtIso": end})
	stages := eventRows(bson.M{"sourceId": "e", "startAtIso": start, "endAtIso": end, "subEventsEnabled": true, "subEventDefinitions": bson.A{bson.M{"id": "s", "durationMinutes": 60}}})
	member := eventRows(bson.M{"role": "Member", "userId": "u"})
	plain := dto.EventSubEventsQuery{EventID: "e"}
	participant := dto.EventSubEventsQuery{EventID: "e", ParticipantOnly: true}
	week := dto.EventSubEventsQuery{EventID: "e", View: "week", RangeStart: "2099-01-01", RangeEnd: "2099-01-07", CalendarCellLimit: new(int32(2)), CalendarTimeZone: "UTC"}
	outside := week
	outside.RangeStart = "2099-01-02"
	access := func(steps ...bson.D) []bson.D { return append(steps, eventPermission(true)...) }
	load := func(steps ...bson.D) []bson.D { return append([]bson.D{main, runtime, none, member}, steps...) }
	if slot, err := mainRuntimeSlot(ctx, nil, &dto.EventDetail{}, nil); err != nil || slot != nil {
		t.Fatal(slot, err)
	}
	if slot, err := mainRuntimeSlot(ctx, nil, &dto.EventDetail{ID: "e"}, bson.M{"generated": true}); err != nil || slot != nil {
		t.Fatal(slot, err)
	}
	for _, tc := range []struct {
		name   string
		q      dto.EventSubEventsQuery
		steps  []bson.D
		status int
		size   int
	}{
		{"lookup", plain, []bson.D{fail}, 503, -1}, {"empty", plain, []bson.D{none}, 200, -1},
		{"invalid zone", dto.EventSubEventsQuery{EventID: "e", RangeStart: "2099-01-01", CalendarTimeZone: "Local"}, []bson.D{main}, 400, -1},
		{"definition", plain, []bson.D{eventRows(bson.M{"sourceId": "e", "pricing": "bad"})}, 503, -1},
		{"runtime", plain, []bson.D{main, fail}, 503, -1}, {"roster", plain, []bson.D{main, runtime, fail}, 503, -1},
		{"policy", plain, []bson.D{main, none, fail}, 503, -1},
		{"no runtime", participant, access(main, none), 200, 0},
		{"outside", outside, access(load()...), 200, 0},
		{"week", week, access(load(none, none)...), 200, 1},
		{"main membership", participant, load(fail), 503, -1},
		{"not participant", participant, access(load(none, none)...), 200, 0},
		{"state", participant, load(none, member, fail), 503, -1},
		{"resources", participant, load(none, member, none, fail), 503, -1},
		{"main", participant, access(load(none, member, none, none)...), 200, 1},
		{"stage state", participant, []bson.D{stages, fail}, 503, -1},
		{"stage membership", participant, []bson.D{stages, none, fail}, 503, -1},
		{"stages", participant, access(stages, none, eventRows(bson.M{"ownerId": "e"}), eventRows(bson.M{"ownerId": "e"})), 200, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			r, status := LoadSubEvents(ctx, db.DB, u, tc.q)
			if status != tc.status || len(db.Commands) != len(tc.steps) || (r == nil) != (tc.size < 0) || r != nil && (len(r.Slots) != tc.size || !r.CanAccessResources) {
				t.Fatal(status, r, len(db.Commands), len(tc.steps))
			}
			if tc.name == "main" && *r.Slots[0].SubEventItems[0].MembersAccepted != 1 {
				t.Fatal(r)
			}
		})
	}
}
