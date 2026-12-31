package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	notify "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/api"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type eventDelivery struct {
	intents    []notify.NotificationIntent
	operations []string
	fail       bool
}

func (d *eventDelivery) Enqueue(ctx context.Context, i notify.NotificationIntent) (*notify.Receipt, error) {
	return d.EnqueueOnce(ctx, "", i)
}
func (d *eventDelivery) EnqueueOnce(_ context.Context, key string, i notify.NotificationIntent) (*notify.Receipt, error) {
	d.operations = append(d.operations, key)
	d.intents = append(d.intents, i)
	if d.fail {
		return nil, errors.New("delivery")
	}
	return &notify.Receipt{}, nil
}

func TestAdjustWaitlist(t *testing.T) {
	fail, ok, miss := testdb.Failure(), testdb.Written(1), testdb.Written(0)
	candidates := eventRows(bson.M{"userId": "last", "actionAtIso": "2026-01-02"}, bson.M{"syncKey": "a", "_id": "3", "userId": "second"}, bson.M{"syncKey": "b", "userId": "third"}, bson.M{"syncKey": "a", "_id": "1", "userId": "first"}, bson.M{})
	for _, tc := range []struct {
		name    string
		total   int
		single  bool
		steps   []bson.D
		fail    bool
		changed int
		want    []string
	}{
		{"reserved", 2, false, nil, false, 0, nil},
		{"read", 4, false, []bson.D{fail}, true, 0, nil},
		{"write", 4, false, []bson.D{candidates, fail}, true, 0, nil},
		{"single", 4, true, []bson.D{candidates, miss, ok}, false, 1, []string{"second"}},
		{"two", 4, false, []bson.D{candidates, ok, ok}, false, 2, []string{"first", "second"}},
		{"request", 1, false, []bson.D{candidates, ok, fail}, true, 0, nil},
		{"reduce", 1, false, []bson.D{candidates, ok, ok}, false, 1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			patch := bson.M{"capacityTotal": tc.total, "acceptedMemberUserIds": []string{"u"}, "invitedMemberUserIds": []string{"u", "v"}}
			result, err := adjustWaitlist(t.Context(), db.DB, "e", "actor", patch, tc.single)
			if (err != nil) != tc.fail || result.changed != tc.changed || !slices.Equal(result.promoted, tc.want) || len(db.Commands) != len(tc.steps) {
				t.Fatal(result, err, len(db.Commands))
			}
			if tc.name == "reduce" && db.Commands[1].Lookup("updates", "0", "q", "userId").StringValue() != "last" {
				t.Fatal(db.Commands)
			}
		})
	}
}

func TestWaitlistRefreshAndSweep(t *testing.T) {
	fail, ok, none := testdb.Failure(), testdb.Written(1), eventRows()
	event := bson.M{"sourceId": "e", "creatorUserId": "c", "capacityTotal": 1}
	main := eventRows(event)
	pending := eventRows(bson.M{"userId": "u", "status": "pending", "requestKind": "waitlist", "role": "Member"})
	invites := eventRows(bson.M{"userId": "u", "status": "pending", "requestKind": "waitlist-invite", "role": "Member"}, bson.M{"userId": "other", "status": "I", "role": "Member"})
	candidate := eventRows(bson.M{"userId": "u", "_id": "m"})
	promoted := []bson.D{main, pending, candidate, ok}
	saved := slices.Concat(promoted, []bson.D{main, pending, ok, none})
	for _, sweep := range []bool{false, true} {
		prefix := "refresh"
		if sweep {
			prefix = "sweep"
		}
		for _, tc := range []struct {
			name    string
			steps   []bson.D
			fail    bool
			changed int
		}{
			{"lookup", []bson.D{fail}, true, 0},
			{"adjust", []bson.D{main, pending, fail}, true, 0},
			{"rebuild", slices.Concat(promoted, []bson.D{fail}), true, 0},
			{"notify", slices.Concat(saved, []bson.D{fail}), true, 0},
			{"success", slices.Concat(saved, []bson.D{ok}), false, 1},
			{"reduce", []bson.D{main, invites, candidate, ok, ok, main, none, ok, none}, false, 1},
		} {
			t.Run(prefix+"/"+tc.name, func(t *testing.T) {
				db := testdb.Offline(t, tc.steps...)
				d := new(eventDelivery)
				var err error
				var n int
				if sweep {
					s := EventScheduler{Refresh: func(_ context.Context, _ *mongo.Database, ids []string) error {
						if !slices.Equal(ids, []string{"u"}) {
							t.Fatal(ids)
						}
						return nil
					}, MembersChanged: func(context.Context, *mongo.Database, string, string) error { return nil }}
					n, err = s.sweepWaitlist(t.Context(), d, event, db.DB)
				} else {
					var result waitlistChange
					result, err = refreshWithWaitlist(t.Context(), db.DB, event, false, d)
					n = result.changed
				}
				if (err != nil) != tc.fail || err == nil && n != tc.changed || len(db.Commands) != len(tc.steps) || (len(d.intents) == 1) != (tc.name == "success") {
					t.Fatal(n, err, len(db.Commands), len(d.intents))
				}
			})
		}
	}
	for _, tc := range []struct {
		event bson.M
		steps []bson.D
	}{
		{event, []bson.D{main, none, ok, none}}, {event, []bson.D{none, pending, ok, none}}, {bson.M{"sourceId": "e", "cancelledAtIso": "now"}, []bson.D{main, pending, ok, none}},
	} {
		db := testdb.Offline(t, tc.steps...)
		if result, err := refreshWithWaitlist(t.Context(), db.DB, tc.event, false, nil); err != nil || result.changed != 0 || len(db.Commands) != 4 {
			t.Fatal(result, err, len(db.Commands))
		}
	}
	for _, tc := range []struct {
		name  string
		steps []bson.D
		fail  bool
	}{
		{"zero", []bson.D{none, none}, false}, {"unchanged", []bson.D{main, none, none}, false}, {"member", promoted, true}, {"refresh", saved, true},
	} {
		db := testdb.Offline(t, tc.steps...)
		s := EventScheduler{MembersChanged: func(context.Context, *mongo.Database, string, string) error {
			if tc.name == "member" {
				return errors.New("members")
			}
			return nil
		}, Refresh: func(context.Context, *mongo.Database, []string) error { return errors.New("refresh") }}
		if n, err := s.sweepWaitlist(t.Context(), nil, event, db.DB); n != 0 || (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.name, n, err, len(db.Commands))
		}
	}
}
