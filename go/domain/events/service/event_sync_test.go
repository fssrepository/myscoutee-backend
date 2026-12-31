package service

import (
	"context"
	"errors"
	media "github.com/fssrepository/myscoutee-base/server/go/domain/media/dto"
	"slices"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
)

func TestBeginEventSync(t *testing.T) {
	ctx := t.Context()
	none, fail := eventRows(), testdb.Failure()
	user := bson.M{"userId": "u"}
	if s, code := beginEventSync(ctx, nil, nil, bson.M{"id": "e"}); s != nil || code != 200 {
		t.Fatal(s, code)
	}
	allow := memberPolicy("actorMatchesSubject")
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		status int
	}{
		{"lookup", []bson.D{fail}, 503}, {"scope", []bson.D{eventRows(bson.M{"workspaceGroupId": "different"})}, 200},
		{"denied", []bson.D{none, none}, 200}, {"policy", []bson.D{none, fail}, 503}, {"collision query", []bson.D{none, allow, none, fail}, 503},
		{"collision", []bson.D{none, allow, none, eventRows(bson.M{})}, 200}, {"snapshot", []bson.D{none, allow, none, none, fail}, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			if s, code := beginEventSync(ctx, db.DB, user, bson.M{"id": "e"}); code != tc.status || s != nil || len(db.Commands) != len(tc.steps) {
				t.Fatal(s, code, len(db.Commands))
			}
		})
	}
}
func TestManagePublished(t *testing.T) {
	if err := (&EventSync{Event: bson.M{}}).managePublished(t.Context(), nil, nil); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	none := eventRows()
	current := normalizeMingle(bson.M{})
	for _, tc := range []struct {
		name        string
		old, fields bson.M
		steps       []bson.D
		unchanged   bool
		rounds      int
	}{
		{"empty", bson.M{}, nil, nil, true, 0}, {"enabled", bson.M{"ticketing": true}, bson.M{"ticketing": false}, nil, true, 0},
		{"accepted", bson.M{"capacityMax": 1}, bson.M{"capacityMax": 1}, nil, false, 0},
		{"same", bson.M{"mingleConfiguration": current}, nil, nil, true, 4},
		{"first", nil, bson.M{"mingleConfiguration": bson.M{"plannedRounds": 500}}, nil, false, 100},
		{"failure", bson.M{"mingleConfiguration": current}, bson.M{"mingleConfiguration": current}, []bson.D{testdb.Failure()}, false, -1},
		{"change", bson.M{"mingleConfiguration": current}, bson.M{"mingleConfiguration": bson.M{"plannedRounds": 2}}, []bson.D{none}, false, 2},
		{"already played", bson.M{"mingleConfiguration": current}, bson.M{"mingleConfiguration": bson.M{"plannedRounds": 2}}, []bson.D{eventRows(bson.M{"currentRoundNumber": 5})}, false, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			s := EventSync{Before: tc.old, Event: bson.M{}}
			if s.Before == nil {
				s.Before = bson.M{}
			}
			s.Before["mode"] = "Mingle"
			if tc.name == "accepted" {
				s.Event["acceptedMembers"] = 2
			}
			err := s.managePublished(ctx, db.DB, tc.fields)
			if (err != nil) != (tc.rounds < 0) {
				t.Fatal(err)
			}
			if err != nil {
				return
			}
			if s.Unchanged != tc.unchanged {
				t.Fatal(s)
			}
			if tc.rounds > 0 && s.Event["mingleConfiguration"].(bson.M)["plannedRounds"] != tc.rounds {
				t.Fatal(s.Event)
			}
			if tc.name == "accepted" && (s.Event["capacityMax"] != 2 || s.Event["full"] != true) {
				t.Fatal(s.Event)
			}
		})
	}
}

func TestEventSyncImages(t *testing.T) {
	for _, tc := range []struct {
		name   string
		old    bson.M
		q      dto.EventSyncRequest
		status int
		first  string
	}{
		{"details", nil, dto.EventSyncRequest{ImageURL: new("url"), ImageDetails: map[string]media.ImageDetailsDTO{"url": {Caption: "photo"}}}, 200, "url"},
		{"legacy", bson.M{"imageUrl": "old"}, dto.EventSyncRequest{}, 200, "old"},
		{"replace", bson.M{"imageUrls": bson.A{"first", "second"}}, dto.EventSyncRequest{ImageURL: new("other")}, 200, "other"},
		{"dedup", nil, dto.EventSyncRequest{ImageURLs: new([]string{"a", "a", "b"})}, 200, "a"},
		{"encode", bson.M{"imageDetails": make(chan string)}, dto.EventSyncRequest{}, 503, ""},
		{"decode", bson.M{"imageDetails": bson.M{"a": 1}}, dto.EventSyncRequest{}, 503, ""},
		{"caption", bson.M{"imageUrl": "a", "imageDetails": bson.M{"a": bson.M{"caption": strings.Repeat("x", 41)}}}, dto.EventSyncRequest{}, 400, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := EventSync{Before: tc.old, Event: bson.M{}}
			if code := s.setImages(&tc.q); code != tc.status || code == 200 && s.Event["imageUrl"] != tc.first {
				t.Fatal(code, s.Event)
			}
		})
	}
}
func TestEventSyncDefinition(t *testing.T) {
	if syncDate("bad", "") != "bad" || syncDate("2026-01-02T03:04", "") != "2026-01-02T03:04:00Z" || syncDate("2026-01-02T03:04:00Z", "") != "2026-01-02T03:04:00Z" {
		t.Fatal("dates")
	}
	for input, want := range map[string]string{"custom": "Custom", "DAILY": "Daily", "weekly": "Weekly", "biweekly": "Bi-weekly", "monthly": "Monthly", "annual": "Yearly", "": "One-time"} {
		if eventFrequency(input) != want {
			t.Fatal(input)
		}
	}
	if eventInitials("", "U") != "U" || eventInitials("ánna", "") != "ÁN" || eventInitials("Test User", "") != "TU" {
		t.Fatal("initials")
	}
	old := bson.M{"sourceLink": "old", "startAtIso": "start", "capacityTotal": 9, "upcomingSlots": bson.A{"old"}}
	s := EventSync{Before: old, Event: bson.M{"expired": true}}
	s.setDefinition(bson.M{"locationCoordinates": bson.M{"longitude": 1, "latitude": 2}}, bson.M{"creatorInitials": "I", "slotsEnabled": true, "slotTemplates": bson.A{nil, bson.M{}, bson.M{"subEventDefinitions": bson.A{}}}, "frequency": "weekly", "status": "DR", "mode": "Mingle", "mingleConfiguration": bson.M{}, "campaignId": "c", "topics": bson.A{"a"}, "pricing": bson.M{}, "autoInviter": true})
	if s.Event["expired"] != true || s.Event["locationGeo"] == nil || s.Event["capacityTotal"] != 9 || s.Event["frequency"] != "Weekly" || s.Event["subEventsEnabled"] != true || s.Event["campaignId"] != "c" || s.Event["status"] != "DR" {
		t.Fatal(s.Event)
	}
	for _, fields := range []bson.M{
		{"parentEventId": "e", "mode": "Mingle", "endAtIso": "end", "sourceLink": "new", "locationCoordinates": bson.M{"longitude": 1}},
		{"eventType": "slot", "capacityMin": 1, "capacityMax": 2, "subEventsEnabled": false, "locationCoordinates": bson.M{}}, {"generated": true, "subEventDefinitions": bson.A{bson.M{}}},
	} {
		s.Event = bson.M{"capacityTotal": 0, "acceptedMembers": 2}
		s.setDefinition(nil, fields)
		if s.Event["eventType"] != "slot" || s.Event["full"] != true || s.Event["locationGeo"] != nil {
			t.Fatal(s.Event)
		}
	}
}
func TestPrepareEventSync(t *testing.T) {
	ctx := t.Context()
	fail, none := testdb.Failure(), eventRows()
	user := bson.M{"userId": "u", "workspaceGroupId": "w"}
	if enabled, err := priorityEnabled(ctx, nil, groups.BaseID("community")); !enabled || err != nil {
		t.Fatal(err)
	}
	if enabled, err := priorityEnabled(ctx, nil, ""); !enabled || err != nil {
		t.Fatal(err)
	}
	create := func(tail ...bson.D) []bson.D {
		return append([]bson.D{none, memberPolicy("actorMatchesSubject"), none, none, none, none}, tail...)
	}
	edit := func(status string, tail ...bson.D) []bson.D {
		return append([]bson.D{eventRows(bson.M{"sourceId": "e", "status": status, "workspaceGroupId": "w", "mode": "Mingle", "mingleConfiguration": normalizeMingle(bson.M{}), "paymentDeadlineHours": 3, "campaignId": "existing"})}, lifecycleAllowed(append([]bson.D{none, none}, tail...)...)...)
	}
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		status int
		found  bool
	}{
		{"nil", nil, 400, false}, {"empty", nil, 200, false}, {"lookup", []bson.D{fail}, 503, false},
		{"unchanged", edit("A"), 200, true}, {"changed", edit("A"), 200, true}, {"published", edit("A", fail), 503, false},
		{"images", create(), 400, false}, {"priority", create(fail), 503, false}, {"community", create(eventRows(bson.M{})), 200, true},
		{"deadline", create(), 400, false}, {"campaign", create(), 403, false}, {"scores", create(), 503, false},
		{"edit", edit("DR"), 200, true}, {"create", create(none), 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			q := &dto.EventSyncRequest{ID: new("e")}
			switch tc.name {
			case "nil":
				q = nil
			case "empty":
				q.ID = nil
			case "changed":
				q.Ticketing = new(true)
			case "published":
				q.MingleConfiguration = &shared.MingleConfiguration{}
			case "images":
				q.ImageURLs = new([]string{"1", "2", "3", "4", "5", "6"})
			case "priority", "community", "create":
				q.SyncKey = new("saved")
				q.CampaignID = new("valid")
				q.AutoInviter = new(true)
			case "deadline":
				q.PaymentDeadlineHours = new(int32(-1))
			case "campaign":
				q.CampaignID = new("new")
			case "edit":
				q.CampaignID = new("existing")
			}
			reads := EventSyncReads{
				ValidateCampaign: func(_ context.Context, _ *mongo.Database, _ bson.M, id string) int {
					if id == "valid" {
						return 200
					}
					return 403
				},
				Scores: func(_ context.Context, _ *mongo.Database, _ bson.M, ids []string) (float64, float64, error) {
					if !slices.Equal(ids, []string{"u"}) {
						t.Fatal(ids)
					}
					if tc.name == "scores" {
						return 0, 0, errors.New("scores")
					}
					return 1, 2, nil
				}}
			s, code := reads.Prepare(ctx, db.DB, user, q)
			if code != tc.status || (s != nil) != tc.found || len(db.Commands) != len(tc.steps) {
				t.Fatal(s, code, len(db.Commands))
			}
			if s != nil && (s.Unchanged != (tc.name == "unchanged") || tc.name == "edit" && s.Event["paymentDeadlineHours"] != 3 || tc.name == "community" && s.Event["autoInviter"] != false) {
				t.Fatal(s)
			}
		})
	}
}

func TestEventSyncCompare(t *testing.T) {
	if err := (&EventSync{Before: bson.M{}, Unchanged: true}).compareDefinition(); err != nil {
		t.Fatal(err)
	}
	old := bson.M{"subEventDefinitions": bson.A{bson.M{"id": "keep"}, bson.M{}}, "slotTemplates": bson.A{bson.M{"subEventDefinitions": bson.A{bson.M{"id": "nested"}}}}}
	row := bson.M{"title": "new", "frequency": "weekly", "mode": "Mingle", "slotTemplates": bson.A{}, "subEventDefinitions": bson.A{bson.M{"id": "keep"}}}
	s := EventSync{Before: old, Event: row, Actor: "u"}
	if err := s.compareDefinition(); err != nil || !slices.Equal(s.Removed, []string{"subevent-2", "nested"}) || !slices.Equal(s.PublicReasons, []string{"details", "schedule", "sub-events"}) || row["paidTermsChangedBy"] != "u" {
		t.Fatal(s, err)
	}
	for _, key := range []string{"location", "startAtIso", "endAtIso", "timeframe", ""} {
		row = bson.M{"subEventDefinitions": bson.A{}}
		if key != "" {
			row[key] = "new"
		}
		s = EventSync{Before: bson.M{}, Event: row}
		if err := s.compareDefinition(); err != nil || len(s.Reasons) > 0 != (key != "") {
			t.Fatal(s, err)
		}
	}
}
func TestEventSyncSave(t *testing.T) {
	ok, fail, none := testdb.Written(1), testdb.Failure(), eventRows()
	for _, tc := range []struct {
		name     string
		old, row bson.M
		steps    []bson.D
		status   int
	}{
		{"unchanged", nil, nil, nil, 200}, {"before", bson.M{"title": make(chan bool)}, nil, nil, 503}, {"after", bson.M{}, bson.M{"capacityMax": "invalid"}, nil, 503},
		{"insert", nil, bson.M{}, []bson.D{ok}, 200}, {"duplicate", nil, bson.M{}, []bson.D{testdb.DuplicateKey()}, 409},
		{"resources", bson.M{}, bson.M{"capacityMin": 1}, []bson.D{fail}, 503},
		{"conflict", bson.M{}, bson.M{}, []bson.D{testdb.Written(0)}, 409}, {"write", bson.M{}, bson.M{}, []bson.D{fail}, 503},
		{"published", bson.M{"_id": "a"}, bson.M{"_id": "a", "capacityMax": 2}, []bson.D{none, ok}, 200},
		{"draft", bson.M{"distanceKm": 2, "title": "same"}, bson.M{"title": "same"}, []bson.D{ok}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := EventSync{ID: "e", Before: tc.old, Event: tc.row, Published: tc.name == "published", Unchanged: tc.name == "unchanged"}
			db := testdb.Offline(t, tc.steps...)
			if code := s.Save(t.Context(), db.DB); code != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(code, len(db.Commands))
			}
			if tc.name == "published" && (len(s.PublicReasons) != 0 || len(s.Reasons) != 1 || s.Event["paidTermsRefundsPending"] != nil) {
				t.Fatal(s)
			}
			if tc.name == "draft" && db.Commands[0].Lookup("updates", "0", "u", "$unset", "distanceKm").Type == 0 {
				t.Fatal(db.Commands)
			}
		})
	}
}
func TestEventSyncRetire(t *testing.T) {
	ctx := t.Context()
	fail, ok, none := testdb.Failure(), testdb.Written(1), eventRows()
	resources := eventRows(bson.M{"assetOwnerUserId": "a", "assetSettingsByType": bson.M{"type": bson.M{"id": bson.M{"addedByUserId": "b"}}}, "supplyContributionEntriesByAssetId": bson.M{"id": bson.A{bson.M{"userId": "c"}}}})
	runtimes := eventRows(bson.M{"_id": "r"})
	s := EventSync{ID: "e", Actor: "u"}
	if s.RetireDefinitions(ctx, nil) != nil || s.SyncMainRuntime(ctx, testdb.Offline(t, fail).DB) == nil {
		t.Fatal("empty")
	}
	s.Removed = []string{"s"}
	for i, steps := range [][]bson.D{{fail}, {resources, fail}, {resources, ok, fail}, {resources, ok, runtimes, fail}, {resources, ok, runtimes, ok, fail}, {resources, ok, none}, {resources, ok, runtimes, ok, ok}} {
		db := testdb.Offline(t, steps...)
		if err := s.RetireDefinitions(ctx, db.DB); (err != nil) != (i < 5) || len(db.Commands) != len(steps) {
			t.Fatal(i, err, len(db.Commands))
		}
	}
	if ids := s.Audience(bson.M{"acceptedMemberUserIds": []string{"u", "v", "v"}}); !slices.Equal(ids, []string{"v", "a", "b", "c"}) {
		t.Fatal(ids)
	}
}
func TestRefreshRuntimeCounts(t *testing.T) {
	ctx := t.Context()
	fail, ok, none := testdb.Failure(), testdb.Written(2), eventRows()
	s := EventSync{ID: "e", Actor: "u"}
	if s.RefreshGroupCounts(ctx, nil) != nil {
		t.Fatal("unchanged")
	}
	s.Reasons = []string{"details"}
	records := eventRows(bson.M{}, bson.M{"ownerId": "e"}, bson.M{"_id": "a", "ownerId": "e", "subEventId": "s"}, bson.M{"_id": "b", "ownerId": "slot", "subEventId": "s", "groupsCount": 0, "status": "A"}, bson.M{"_id": "c", "ownerId": "e", "subEventId": "s", "groupsCount": 1})
	rows := eventRows(scheduledEvent(nil, scheduledStage("s")))
	invalid := eventRows(bson.M{"sourceId": "e", "subEventDefinitions": bson.A{"bad"}})
	manual := eventRows(bson.M{"ownerId": "a", "groupId": "custom"})
	for i, steps := range [][]bson.D{{fail}, {records, fail}, {records, invalid}, {records, rows, fail}, {records, rows, manual, fail}, {none}, {records, none, none}, {records, rows, manual, ok}} {
		db := testdb.Offline(t, steps...)
		if err := s.RefreshGroupCounts(ctx, db.DB); (err != nil) != (i < 5) || len(db.Commands) != len(steps) {
			t.Fatal(i, err, len(db.Commands))
		}
		if i == 7 {
			writes := db.Commands[3].Lookup("updates").Array()
			if writes.Index(0).Document().Lookup("u", "$set", "groupsCount").AsInt64() != 2 || writes.Index(1).Document().Lookup("u", "$set", "groupsCount").AsInt64() != 1 {
				t.Fatal(writes)
			}
		}
	}
}
func TestEventSyncCanonicalAndTickets(t *testing.T) {
	ctx := t.Context()
	none, fail := eventRows(), testdb.Failure()
	s := EventSync{ID: "e", Event: bson.M{"ticketing": true}}
	if s.TicketingEnabled() || s.SyncTickets(ctx, testdb.Offline(t, fail).DB, eventWork("")) == nil {
		t.Fatal("new")
	}
	s.Published = true
	s.Before = bson.M{"ticketing": true}
	if s.SyncTickets(ctx, nil, eventWork("refresh")) != nil {
		t.Fatal("unchanged")
	}
	s.Before["ticketing"] = false
	if !s.TicketingEnabled() || s.SyncTickets(ctx, testdb.Offline(t, none).DB, eventWork("refresh")) == nil {
		t.Fatal("refresh")
	}
	s.Event["ticketing"] = false
	if s.TicketingEnabled() {
		t.Fatal("disabled")
	}
	rows := eventRows(bson.M{"sourceId": "e", "status": "D"}, bson.M{"sourceId": "e", "status": "A"})
	for i, steps := range [][]bson.D{{fail}, {none, none, fail}, {none, none}, {none, none, none}, {none, none, rows}} {
		s.Unchanged = i == 2
		db := testdb.Offline(t, steps...)
		first, best, _, err := s.Canonical(ctx, db.DB)
		if (err != nil) != (i < 2) || len(db.Commands) != len(steps) || i == 4 && (first["status"] != "D" || best["status"] != "A") {
			t.Fatal(i, first, best, err, len(db.Commands))
		}
	}
}
func TestEventSyncTags(t *testing.T) {
	s := EventSync{}
	for _, tc := range []struct {
		q    dto.EventSyncRequest
		want string
	}{
		{dto.EventSyncRequest{}, "Organized"}, {dto.EventSyncRequest{Generated: new(true)}, "Random"}, {dto.EventSyncRequest{Generated: new(false), EventType: new("Tournament")}, "Tournament"}, {dto.EventSyncRequest{Frequency: new("weekly")}, "Recurring"}, {dto.EventSyncRequest{EventType: new("recurring")}, "Recurring"},
		{dto.EventSyncRequest{SlotsEnabled: new(true)}, "Multi-slot"}, {dto.EventSyncRequest{SlotsEnabled: new(false), SlotTemplates: new([]shared.EventSlotTemplate{{}})}, "Multi-slot"}, {dto.EventSyncRequest{Topics: new([]string{}), SlotTemplates: new([]shared.EventSlotTemplate{})}, "Organized"},
	} {
		if tags := s.Tags(&tc.q); tags["eventType"] != tc.want {
			t.Fatal(tags)
		}
	}
	if tags := s.Tags(&dto.EventSyncRequest{Topics: new([]string{"", "sport"}), Location: new("Town")}); tags["city"] != "Town" || tags["topic"] != "sport" {
		t.Fatal(tags)
	}
}
