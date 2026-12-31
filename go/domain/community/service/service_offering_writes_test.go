package service

import (
	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/community/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"strings"
	"testing"
)

func TestOfferingSlots(t *testing.T) {
	for _, name := range []string{"nil", "too many", "no start", "no end", "empty", "start", "end", "reversed", "nil slot", "no id", "blank", "duplicate", "no time", "invalid time", "definitions", "date", "blank date", "dated", "disabled", "enabled"} {
		t.Run(name, func(t *testing.T) {
			q := dto.ServiceOffering{StartAtISO: new(taskStart), EndAtISO: new(voteEnd), SlotsEnabled: true}
			s := &shared.EventSlotTemplate{ID: new("id"), StartAt: new(taskStart)}
			slots := []*shared.EventSlotTemplate{s}
			valid := false
			switch name {
			case "nil":
				slots = nil
			case "too many":
				slots = make([]*shared.EventSlotTemplate, 367)
			case "no start":
				q.StartAtISO = nil
			case "no end":
				q.EndAtISO = nil
			case "empty":
				slots = slots[:0]
			case "start":
				q.StartAtISO = new("bad")
			case "end":
				q.EndAtISO = new("bad")
			case "reversed":
				q.EndAtISO = q.StartAtISO
			case "nil slot":
				slots[0] = nil
			case "no id":
				s.ID = nil
			case "blank":
				s.ID = new(" ")
			case "duplicate":
				slots = append(slots, s)
			case "no time":
				s.StartAt = nil
			case "invalid time":
				s.StartAt = new("bad")
			case "definitions":
				s.SubEventDefinitions = []shared.SubEventDefinition{{}}
			case "date":
				s.OverrideDate = new("2025-02-29")
			case "blank date":
				s.OverrideDate = new(" ")
				valid = true
			case "dated":
				s.OverrideDate = new("2024-02-29")
				valid = true
			case "disabled":
				q.SlotsEnabled = false
				valid = true
			case "enabled":
				valid = true
			}
			if validOfferingSlots(&q, slots) != valid || valid && len(q.SlotTemplates) != 1 || !q.SlotsEnabled && q.StartAtISO != nil {
				t.Fatal(q)
			}
		})
	}
}

func newOfferingRequest() dto.SaveOffering {
	return dto.SaveOffering{ServiceOffering: dto.ServiceOffering{Title: new(" Title "), Description: new(" Desc "), Category: "fitness", DurationMinutes: 60, Frequency: "Weekly"}, ImageURLs: []*string{}, StaffAccountIDs: []*string{new("owner")}, Languages: []*string{new("en"), new("en")}, SlotTemplates: []*shared.EventSlotTemplate{}}
}
func TestInvalidOffering(t *testing.T) {
	long := new(strings.Repeat("x", 121))
	for _, name := range []string{"nil title", "blank", "long", "nil desc", "desc", "category", "images", "languages", "empty", "staff", "distance", "frequency", "short", "duration", "nil image", "nil language", "nil staff", "slots"} {
		t.Run(name, func(t *testing.T) {
			q := newOfferingRequest()
			switch name {
			case "nil title":
				q.Title = nil
			case "blank":
				q.Title = new("  ")
			case "long":
				q.Title = long
			case "nil desc":
				q.Description = nil
			case "desc":
				q.Description = long
			case "category":
				q.Category = "bad"
			case "images":
				q.ImageURLs = make([]*string, 5)
			case "languages":
				q.Languages = make([]*string, 21)
			case "empty":
				q.StaffAccountIDs = nil
			case "staff":
				q.StaffAccountIDs = make([]*string, 101)
			case "distance":
				q.MaxDistanceKm = new(-1.)
			case "frequency":
				q.Frequency = "bad"
			case "short":
				q.DurationMinutes = 4
			case "duration":
				q.DurationMinutes = 1441
			case "nil image":
				q.ImageURLs = nil
			case "nil language":
				q.Languages = nil
			case "nil staff":
				q.StaffAccountIDs[0] = nil
			case "slots":
				q.SlotTemplates = nil
			}
			if _, s := SaveOffering(t.Context(), nil, "owner", q); s != 400 {
				t.Fatal(s)
			}
		})
	}
}

func TestSaveOfferings(t *testing.T) {
	none, fail, w := communityRows(), testdb.Failure(), testdb.Written(1)
	owner := communityRows(offerProfile("owner", 1))
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"members", 503}, {"unaccepted", 400}, {"profile", 503}, {"missing profile", 404}, {"foreign image", 400},
		{"duplicate", 409}, {"create", 200}, {"missing", 404}, {"other", 403}, {"trash", 403}, {"unversioned", 409}, {"nil", 409}, {"stale", 409}, {"conflict", 409}, {"write", 503}, {"edit", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := newOfferingRequest()
			steps := []bson.D{communityMembers(), owner, w}
			switch tc.name {
			case "members":
				steps[0] = fail
			case "unaccepted":
				steps[0] = none
			case "profile":
				steps[1] = fail
			case "missing profile":
				steps[1] = none
			case "foreign image":
				q.ImageURLs = []*string{new("/media/private?key=foreign")}
			case "duplicate":
				steps[2] = testdb.DuplicateKey()
			case "create":
				q.ImageURLs = []*string{new("/media/public?key=images/system/x")}
			default:
				row := offerRow("a", "owner")
				q.ID, q.Version, q.SourceLink = new("a"), new(int64(1)), new(" link ")
				switch tc.name {
				case "other":
					row["ownerAccountId"] = "other"
				case "trash":
					row["status"] = "trash"
				case "unversioned":
					delete(row, "version")
				case "nil":
					q.Version = nil
				case "stale":
					q.Version = new(int64(0))
				}
				steps = []bson.D{communityMembers(), communityRows(row), owner, w}
				switch tc.name {
				case "missing":
					steps[1] = none
				case "conflict":
					steps[3] = testdb.Written(0)
				case "write":
					steps[3] = fail
				}
			}
			db := testdb.Offline(t, steps...)
			got, s := SaveOffering(t.Context(), db.DB, "owner", q)
			if s != tc.status {
				t.Fatal(s, len(db.Commands))
			}
			if s == 200 {
				item := got["service"].(dto.ServiceOffering)
				if *item.Title != "Title" || *item.Description != "Desc" || len(item.Languages) != 1 || item.OwnerAccountID != "owner" {
					t.Fatal(item)
				}
				if q.ID == nil {
					if *item.ID == "" || *item.Version != 0 || item.Status != "draft" {
						t.Fatal(item)
					}
				} else if *item.SourceLink != "link" || *item.Version != 2 || item.Status != "published" || db.Commands[3].Lookup("updates", "0", "u", "_id").Type != 0 {
					t.Fatal(item)
				}
			}
		})
	}
}

func TestOfferingActions(t *testing.T) {
	for _, tc := range []struct {
		action, from, to string
		want             int
	}{
		{"publish", "draft", "published", 200}, {"unpublish", "published", "draft", 200}, {"restore", "trash", "draft", 200}, {"trash", "draft", "trash", 200},
		{"trash", "trash", "", 400}, {"publish", "published", "", 400}, {"restore", "draft", "", 400}, {"unpublish", "draft", "", 400}, {"bad", "draft", "", 400},
		{"publish", "missing", "", 404}, {"publish", "foreign", "", 403}, {"publish", "profile error", "", 503}, {"publish", "no profile", "", 404}, {"publish", "nil version", "", 409},
	} {
		row := offerRow("a", "owner")
		row["status"] = tc.from
		owner := communityRows(offerProfile("owner", 1))
		switch tc.from {
		case "foreign":
			row["ownerAccountId"] = "other"
		case "profile error":
			row["status"] = "draft"
			owner = testdb.Failure()
		case "no profile":
			row["status"] = "draft"
			owner = communityRows()
		case "nil version":
			row["status"] = "draft"
			delete(row, "version")
		}
		offer := communityRows(row)
		if tc.from == "missing" {
			offer = communityRows()
		}
		db := testdb.Offline(t, offer, owner, testdb.Written(1))
		got, s := OfferingAction(t.Context(), db.DB, "owner", "a", tc.action)
		if s != tc.want || s == 200 && got["service"].(dto.ServiceOffering).Status != tc.to {
			t.Fatal(tc, s, got)
		}
	}
}
