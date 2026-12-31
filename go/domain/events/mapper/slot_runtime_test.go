package mapper

import (
	"math"
	"slices"
	"testing"
	"time"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	assets "github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSlotOrdersUseWholeEndAndOwnMainEvent(t *testing.T) {
	for _, tc := range []struct {
		now, order string
		count      int
	}{
		{"2027-04-01T10:59:59.999", "", 1}, {"2027-04-01T10:59", "past", 0},
		{"2027-04-01T11:00", "", 0}, {"2027-04-01T11:00", " PAST ", 1},
	} {
		s := slotQuery(t, dto.EventSubEventsQuery{Order: tc.order}, tc.now)
		p := dto.EventDetail{Generated: true, ID: "booked", SlotTemplateID: "morning", Title: "Sailing", StartAtISO: "2027-04-01T09:00", EndAtISO: "2027-04-01T11:00", CapacityMin: new(2), CapacityMax: new(6), AcceptedMembers: 3, PendingMembers: 1}
		page := s.Page("trip", &p)
		if page.Total != tc.count || len(page.Slots) != tc.count {
			t.Fatal(tc, page.Total)
		}
		if tc.count == 0 {
			continue
		}
		slot := page.Slots[0]
		if SlotOwner(&slot) != "booked" || slot.ParentEventID != "trip" || len(slot.SubEventItems) != 1 {
			t.Fatal(slot)
		}
		item := slot.SubEventItems[0]
		if value(item.ID) != "main-event:booked" || value(item.EventID) != "trip" || value(item.RuntimeKind) != "MAIN_EVENT" || value(item.SlotDurationMinutes) != 120 || value(item.MembersAccepted) != 3 || value(item.MembersPending) != 1 || value(item.CapacityMax) != 6 || value(item.CapacityMin) != 2 {
			t.Fatal(item)
		}
		if kept, cells := s.Compact(page.Slots); len(kept) != 1 || len(cells) != 0 {
			t.Fatal(kept, cells)
		}
		s.Query.Page = 1
		if next := s.Page("trip", &p); next.Total != 1 || len(next.Slots) != 0 {
			t.Fatal(next)
		}
	}
}

func TestMingleStageCountersAndTournamentProgress(t *testing.T) {
	p := dailySlots()
	p.SlotsEnabled = false
	p.Mode = "Mingle"
	p.CapacityMax = new(8)
	p.MingleConfiguration = &shared.MingleConfiguration{GroupSize: new(int32(4)), PlannedRounds: new(int32(2)), RoundDurationMinutes: new(int32(18)), BreakDurationMinutes: new(int32(5))}
	p.SubEvents = []shared.SubEventItem{{}, {ID: new("mingle-round-1"), MembersAccepted: new(int32(5)), GroupsPending: new(int32(-3)), CarsPending: new(int32(1))}}
	s := slotQuery(t, dto.EventSubEventsQuery{}, "2027-01-01")
	page := s.Page("party", &p)
	if page.Total != 1 || SlotOwner(&page.Slots[0]) != "party" {
		t.Fatal(page)
	}
	slot := &page.Slots[0]
	if len(slot.SubEventItems) != 2 || slot.ID != "party:default" {
		t.Fatal(slot)
	}
	first, second := &slot.SubEventItems[0], &slot.SubEventItems[1]
	if value(first.MembersAccepted) != 5 || value(first.CarsPending) != 1 || value(first.SlotDurationMinutes) != 18 || value(second.SlotStartOffsetMinutes) != 23 || value(first.StageStatus) != "RS" || value(second.Name) != "Round 2" {
		t.Fatal(first, second)
	}
	ApplySlotStates(page.Slots, nil, map[[2]string]bson.M{
		{"party", "mingle-round-1"}: {"stageStatus": " F ", "stageFinalizedByUserId": " member ", "stageResultRevision": 3, "groupsCount": 2},
		{"party", "mingle-round-2"}: {"stageStatus": "S", "stageStatusReason": " "},
	})
	if value(first.StageFinalizedByUserID) != "member" || value(first.GroupsPending) != 0 || value(first.GroupsCount) != 2 || value(first.StageResultRevision) != 3 || value(second.StageStatusReason) != "awaiting-tournament-start" {
		t.Fatal(first, second)
	}
	if stage := slot.CurrentStage; stage == nil || value(stage.ID) != "mingle-round-2" || value(stage.TotalStages) != 2 || value(stage.StageNumber) != 2 || value(stage.Status) != "S" {
		t.Fatal(stage)
	}
	p.MingleConfiguration = nil
	if rounds := slotDefinitions(&p, nil); len(rounds) != 4 || value(rounds[1].OffsetMinutes) != 5 {
		t.Fatal(rounds)
	}
	p.SubEventsEnabled = false
	if got := s.Page("party", &p); got.Total != 0 {
		t.Fatal(got)
	}
}

func TestRuntimeStagesUseStoredStagesOrConstructTimeline(t *testing.T) {
	row := bson.M{"startAtIso": "2027-04-01T10:00", "subEventDefinitions": bson.A{
		bson.M{"id": " first ", "name": "Start", "offsetMinutes": 5, "durationMinutes": 30, "tournamentLeaderboardType": "Score"},
		bson.M{"timing": "After", "offsetMinutes": 5, "durationMinutes": 20, "optional": true},
		bson.M{"offsetMinutes": 10, "durationMinutes": -1, "tournamentLeaderboardType": "Fifa"},
	}}
	stages, err := RuntimeStages(row)
	if err != nil || len(stages) != 3 {
		t.Fatal(stages, err)
	}
	for i, want := range []int32{5, 40, 50} {
		stage := stages[i].(bson.M)
		if stage["slotStartOffsetMinutes"] != want || stage["runtimeKind"] != nil || stage["eventId"] != nil || stage["groupsCount"] != nil {
			t.Fatal(stage)
		}
		if i == 1 && stage["id"] != "subevent-2" {
			t.Fatal(stage)
		}
	}
	row["subEventsEnabled"] = false
	if got, err := RuntimeStages(row); err != nil || got != nil {
		t.Fatal(got, err)
	}
	row["subEvents"] = bson.A{bson.M{"id": "stored"}}
	if got, err := RuntimeStages(row); err != nil || len(got) != 1 || got[0].(bson.M)["id"] != "stored" {
		t.Fatal(got, err)
	}
	if got, err := RuntimeStages(nil); err != nil || got != nil {
		t.Fatal(got, err)
	}
	if _, err := RuntimeStages(bson.M{"subEventDefinitions": bson.A{"bad"}}); err == nil {
		t.Fatal("accepted invalid stage")
	}
}

func TestSlotCapacityAndContributionsDoNotWrap(t *testing.T) {
	p := dto.EventDetail{ID: "booking", EventType: "slot", StartAtISO: "2027-04-01", EndAtISO: "2027-04-02"}
	slots := slotQuery(t, dto.EventSubEventsQuery{}, "2027-01-01").Page("trip", &p).Slots
	key := [2]string{"booking", "main-event:booking"}
	data := bson.M{
		"assetSettingsByType":                bson.M{"Supplies": bson.M{"a": bson.M{"capacityMin": int32(math.MaxInt32), "capacityMax": int32(math.MaxInt32)}, "b": bson.M{"capacityMin": 1, "capacityMax": 10}}},
		"supplyContributionEntriesByAssetId": bson.M{"a": bson.A{bson.M{"quantity": int32(math.MaxInt32)}, bson.M{"quantity": 1}}},
	}
	ApplySlotStates(slots, map[[2]string]bson.M{key: data}, nil)
	item := slots[0].SubEventItems[0]
	if value(item.SuppliesAccepted) != math.MaxInt32 || value(item.SuppliesCapacityMin) != math.MaxInt32 || value(item.SuppliesCapacityMax) != math.MaxInt32 {
		t.Fatal(value(item.SuppliesAccepted), value(item.SuppliesCapacityMin), value(item.SuppliesCapacityMax))
	}
}

func TestResourceStateAndSlotMetrics(t *testing.T) {
	oid := bson.NewObjectID()
	row := bson.M{"ownerId": " slot ", "subEventId": "main-event:slot", "assetOwnerUserId": " person ",
		"assetAssignmentIds": bson.M{"Transport": bson.A{"car", "car"}, " ": bson.A{"ignored"}, "Empty": bson.A{}},
		"assetSettingsByType": bson.M{
			" ": bson.M{}, "bad": bson.M{"entry": 1},
			"Transport": bson.M{"car": bson.M{"capacityMin": 1, "capacityMax": 4, "routes": bson.A{"here", 1}, "routeEnabled": false}},
			"Supplies":  bson.M{"food": bson.M{"capacityMax": 10, "routes": bson.A{"pickup"}}, " ": bson.M{}}},
		"supplyContributionEntriesByAssetId": bson.M{"food": bson.A{bson.M{"_id": oid, "quantity": 3}, bson.M{"id": "note", "quantity": 2}, "bad"}, " ": bson.A{}},
		"resourceMetricsByType":              bson.M{"Accommodation": bson.M{"accepted": 2, "pending": 3, "capacityMin": 2, "capacityMax": 6}, "bad": 1, " ": bson.M{}},
	}
	state := ResourceState(row, []assets.AssetDetail{{Type: new("Transport")}, {}})
	if state.OwnerID != "slot" || state.AssetOwnerUserID != "person" || !slices.Equal(state.AssetAssignmentIDs["Transport"], []string{"car"}) || len(state.AssetSettingsByType) != 2 || len(state.FallbackAssetCardsByType["Transport"]) != 1 {
		t.Fatal(state)
	}
	car := state.AssetSettingsByType["Transport"]["car"]
	if value(car.RouteEnabled) || !slices.Equal(car.Routes, []string{"here"}) || !value(state.AssetSettingsByType["Supplies"]["food"].RouteEnabled) {
		t.Fatal(car)
	}
	if entries := state.SupplyContributionEntriesByAssetID["food"]; len(entries) != 2 || entries[0].ID != oid.Hex() || entries[1].ID != "note" {
		t.Fatal(entries)
	}
	page := []dto.EventSubEventsSlot{{ID: "slot", SubEventItems: []shared.SubEventItem{MainEventItem(&dto.EventDetail{}, "event", "slot", "", "")}}}
	ApplySlotStates(page, map[[2]string]bson.M{{"slot", "main-event:slot"}: row}, nil)
	item := page[0].SubEventItems[0]
	if value(item.CarsAccepted) != 1 || value(item.CarsCapacityMax) != 4 || value(item.AccommodationAccepted) != 2 || value(item.AccommodationPending) != 3 || value(item.SuppliesAccepted) != 5 || value(item.SuppliesCapacityMax) != 10 {
		t.Fatal(item)
	}
	ApplySlotStates(page, nil, nil)
	if value(page[0].SubEventItems[0].SuppliesAccepted) != 5 {
		t.Fatal("missing record reset existing counts")
	}
}

func TestSlotWithoutStagesUsesBookingDuration(t *testing.T) {
	p := dailySlots()
	p.SubEventsEnabled = false
	p.StartAtISO, p.EndAtISO = "2027-04-01T19:00", "2027-04-03T02:00"
	p.SlotTemplates[0].StartAt = new("2027-04-01T19:00")
	s := slotQuery(t, dto.EventSubEventsQuery{}, "2027-04-02T00:00")
	result := s.Page("trip", &p)
	if result.Total != 2 || len(result.Slots) != 2 {
		t.Fatal(result)
	}
	for _, slot := range result.Slots {
		if slotDate(slot.EndAt).Sub(slotDate(slot.StartAt)) != 7*time.Hour || value(slot.SubEventItems[0].ID) != "main-event:"+slot.ID {
			t.Fatal(slot)
		}
	}
	p.Frequency = "one-time"
	if page := s.Page("trip", &p); page.Total != 1 || value(page.Slots[0].SubEventItems[0].SlotDurationMinutes) != 31*60 {
		t.Fatal(page)
	}
	p.StartAtISO = "invalid"
	if page := s.Page("trip", &p); page.Total != 0 {
		t.Fatal(page)
	}
}
