package service

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func TestProviderAgenda(t *testing.T) {
	if _, s := ProviderAgenda(t.Context(), nil, "owner", "bad", "bad"); s != 400 {
		t.Fatal(s)
	}
	active := communityCase()
	inactive := communityCase()
	inactive["_id"] = "inactive"
	inactive["memberStates"] = bson.M{"owner": "removed"}
	a := booked()
	a.ProviderAccountID = "owner"
	a.CustomerAccountID = "customer"
	cancelled, missing, early, removed := a, a, a, a
	cancelled.Status = "cancelled"
	missing.CaseID = "missing"
	removed.CaseID = "inactive"
	early.StartAtISO = taskStart
	early.EndAtISO = taskStart
	cal := communityRows(bookingCalendar(a, cancelled, missing, early, removed))
	task := func(at string, end any) bson.M {
		return bson.M{"title": at, "startAtIso": at, "endAtIso": end, "assigneeAccountIds": bson.A{"owner"}}
	}
	deleted := task(slotTime, nil)
	deleted["status"] = "deleted"
	active["boardTasks"] = bson.A{deleted, bson.M{}, task("bad", nil), task("2099-01-03T00:00:00Z", nil), task(taskStart, nil), task(taskStart, taskStart), task("2099-01-01T22:00:00Z", slotTime), task(slotEnd, nil)}
	cases := communityRows(active, inactive)
	steps := []bson.D{cal, cases, communityRows(offerRow("s", "owner")), communityRows(bson.M{"userId": "customer", "name": "Customer"}), cases}
	for i := range steps {
		replies := append([]bson.D{}, steps[:i]...)
		if _, s := ProviderAgenda(t.Context(), testdb.Offline(t, append(replies, testdb.Failure())...).DB, "owner", bookingDay, bookingDay); s != 503 {
			t.Fatal(i, s)
		}
	}
	got, s := ProviderAgenda(t.Context(), testdb.Offline(t, steps...).DB, "owner", bookingDay, bookingDay)
	if s != 200 || len(got) != 3 || got[0]["task"] == nil || got[1]["serviceTitle"] != "Music" || got[1]["customerName"] != "Customer" || got[2]["serviceTitle"] != slotEnd {
		t.Fatal(got, s)
	}
	if got, s := ProviderAgenda(t.Context(), testdb.Offline(t, communityRows(), communityRows()).DB, "owner", bookingDay, bookingDay); s != 200 || len(got) != 0 {
		t.Fatal(got, s)
	}
}
