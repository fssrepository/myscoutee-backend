package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
)

func TestSuppressionSources(t *testing.T) {
	for _, tc := range []struct{ profile, status, want string }{
		{"deleted", "B", "D"}, {"blocked", "D", "D"}, {"blocked", "I", "B"}, {"inactive", " b ", "B"}, {"inactive", "", "I"}, {"", "i", "I"}, {"active", "A", ""},
	} {
		if got := suppressed(bson.M{"profileStatus": tc.profile, "status": tc.status}); got != tc.want {
			t.Error(tc, got)
		}
	}
}

func TestStatusPropagationBatchesWorkspacesAndRetainsMembershipScope(t *testing.T) {
	db := testdb.Offline(t,
		testdb.Rows("activityMembers",
			bson.M{"ownerType": "event", "ownerId": "e", "userId": "member", "role": "Member"},
			bson.M{"ownerType": "event", "ownerId": "e", "userId": "changed", "role": "Admin"},
			bson.M{"ownerType": "event", "ownerId": "e", "userId": "other", "role": "Member"},
			bson.M{"ownerType": "event", "ownerId": "guest", "role": "Member"},
			bson.M{"ownerType": "asset", "ownerId": "asset", "role": "Manager"},
			bson.M{"ownerType": "asset", "ownerId": "ignored", "role": "Member"}, bson.M{}),
		testdb.Rows("events", bson.M{}, bson.M{"sourceId": "e", "creatorUserId": "owner", "admins": bson.A{4, "other", "changed"}, "status": "A", "endAtIso": "2099-01-01T00:00:00Z"},
			bson.M{"sourceId": "guest", "workspaceGroupId": "unknown"},
			bson.M{"sourceId": "ended", "creatorUserId": "changed", "startAtIso": "2000-01-01T00:00:00Z", "workspaceGroupId": "work"},
			bson.M{"sourceId": "old", "admins": bson.A{"changed"}, "endAtIso": "2000-01-01T00:00:00Z"},
			bson.M{"sourceId": "unused"}),
		testdb.Rows("activityMembers", bson.M{"ownerId": "unrelated"}, bson.M{"ownerId": "e", "userId": "other", "role": "Admin"}, bson.M{"ownerId": "e", "userId": "member", "role": "Member"}),
		testdb.Rows("users", bson.M{"userId": "changed", "profileStatus": "blocked"}, bson.M{"userId": "owner", "status": "A"}),
		testdb.Written(1),
		testdb.Rows("assets", bson.M{"assetId": "asset", "ownerUserId": "owner", "status": "A"},
			bson.M{"assetId": "released", "ownerReleasedAtIso": "now", "ownerUserId": "changed", "workspaceGroupId": "work"},
			bson.M{"assetId": "trash", "status": "T", "ownerUserId": "changed", "workspaceGroupId": "work"},
			bson.M{"assetId": "ignored"}),
		testdb.Rows("activityMembers", bson.M{"ownerId": "asset", "role": "Manager", "userId": "changed"}),
		testdb.Rows("users", bson.M{"userId": "changed", "status": "I"}),
		testdb.Written(1), testdb.Rows("users", bson.M{"userId": "owner", "workspaceGroupId": "work"}))
	calls := 0
	service := ModelStatus{Outbox: jobs.Outbox{DB: db.DB, Routing: jobs.Routing{Workspaces: func(_ context.Context, _ *mongo.Database, ids []string) (map[string]jobs.Workspace, error) {
		calls++
		slices.Sort(ids)
		if !slices.Equal(ids, []string{"unknown", "work"}) {
			t.Fatal(ids)
		}
		return map[string]jobs.Workspace{"work": {BaseID: "base"}}, nil
	}}}}
	got, err := service.Apply(t.Context(), []string{"changed", "member"})
	if err != nil || calls != 1 || len(got.Events) != 3 || len(got.Assets) != 3 || got.Conflict || len(db.Commands) != 10 {
		t.Fatal(got, err, db.Commands)
	}
	if got.Events["e"].Actor != "member" || got.Events["guest"].Group != nil || *got.Events["e"].Group != "base" || *got.Assets["asset"].Group != "base" {
		t.Fatal(got)
	}
	owners, _ := db.Commands[9].Lookup("filter", "userId", "$in").Array().Values()
	if len(owners) != 1 || owners[0].StringValue() != "owner" {
		t.Fatal(owners)
	}
	for _, idx := range []int{4, 8} {
		update := db.Commands[idx].Lookup("updates", "0", "u").Document()
		if update.Lookup("$set", "status").StringValue() != "UR" || update.Lookup("$push", "lifecycleWork", "notification", "recipientUserIds", "0").StringValue() != "owner" {
			t.Fatal(update)
		}
	}
}

func TestStatusReadAndWriteFailures(t *testing.T) {
	if got, err := (ModelStatus{}).Apply(t.Context(), nil); err != nil || len(got.Events) != 0 {
		t.Fatal(got, err)
	}
	steps := []bson.D{testdb.Rows("activityMembers"), testdb.Rows("events", bson.M{"sourceId": "e", "creatorUserId": "user", "status": "A"}), testdb.Rows("activityMembers"), testdb.Rows("users", bson.M{"userId": "user", "status": "B"}), testdb.Written(1), testdb.Rows("assets")}
	for i := range len(steps) + 1 {
		replies := append(slices.Clone(steps[:i]), testdb.Failure())
		db := testdb.Offline(t, replies...)
		s := ModelStatus{Outbox: jobs.Outbox{DB: db.DB}}
		if _, err := s.Apply(t.Context(), []string{"user"}); err == nil || len(db.Commands) != len(replies) {
			t.Fatalf("step %d: %v %v", i, err, db.Commands)
		}
	}
	db := testdb.Offline(t, testdb.Rows("activityMembers"), testdb.Rows("events"), testdb.Rows("assets", bson.M{"assetId": "old", "ownerUserId": "user", "status": "T"}), testdb.Rows("users"))
	if got, err := (ModelStatus{Outbox: jobs.Outbox{DB: db.DB}}).Apply(t.Context(), []string{"user"}); err != nil || got.Assets["old"].Group != nil {
		t.Fatal(got, err)
	}
	failure := errors.New("directory unavailable")
	s := ModelStatus{Outbox: jobs.Outbox{Routing: jobs.Routing{Workspaces: func(context.Context, *mongo.Database, []string) (map[string]jobs.Workspace, error) {
		return nil, failure
	}}}}
	if err := s.route(t.Context(), StatusTargets{Assets: map[string]*StatusDependent{"a": {space: "a"}}}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
}

func TestModelStatusAtomicTransitions(t *testing.T) {
	for _, tc := range []struct {
		name, kind, current, saved string
		admins                     []string
		extra                      bson.M
		want                       string
		conflict                   bool
	}{
		{"moderated", "event", "A", "", []string{"blocked"}, bson.M{"moderationStatus": "rejected"}, "", false},
		{"active", "event", "A", "", []string{"active"}, nil, "", false},
		{"no owner", "asset", "B", "", nil, nil, "", false},
		{"full", "event", "I", "", []string{"active"}, bson.M{"capacityTotal": 2}, "", false},
		{"open", "event", "D", "", []string{"active"}, bson.M{"capacityTotal": 3}, "A", false},
		{"no limit", "event", "UR", "", []string{"active"}, nil, "A", false},
		{"restore custom", "asset", "B", "P", []string{"active"}, nil, "P", false},
		{"no change", "event", "B", "A", []string{"blocked"}, nil, "", false},
		{"update reason", "event", "I", "P", []string{"blocked", "inactive"}, bson.M{"_id": "event", "updatedDate": "stamp"}, "B", false},
		{"repair suppressed", "asset", "I", "", []string{"inactive"}, nil, "I", false},
		{"lost write", "asset", "A", "", []string{"deleted"}, nil, "D", true},
		{"review", "asset", "A", "", []string{"active", "inactive"}, nil, "UR", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 1
			if tc.conflict {
				n = 0
			}
			db := testdb.Offline(t, testdb.Written(n))
			s := ModelStatus{Outbox: jobs.Outbox{DB: db.DB}}
			row := bson.M{"_id": bson.NewObjectID(), "version": 7, "status": tc.current, "statusBeforeSuppression": tc.saved}
			for k, v := range tc.extra {
				row[k] = v
			}
			out := StatusTargets{}
			roles := responsibility{admins: tc.admins, accepted: 2, members: []string{"member"}}
			err := s.applyStatus(t.Context(), tc.kind, "id", row, &roles, map[string]string{"blocked": "B", "inactive": "I", "deleted": "D"}, &out)
			if err != nil || out.Conflict != tc.conflict {
				t.Fatal(out, err)
			}
			if tc.want == "" {
				if len(db.Commands) != 0 {
					t.Fatal(db.Commands)
				}
				return
			}
			cmd := db.Commands[0].Lookup("updates", "0").Document()
			filter, u := cmd.Lookup("q").Document(), cmd.Lookup("u").Document()
			work := u.Lookup("$push", "lifecycleWork").Document()
			if filter.Lookup("version").AsInt64() != 7 || filter.Lookup("lifecycleWork.31", "$exists").Boolean() || u.Lookup("$set", "status").StringValue() != tc.want || work.Lookup("revision").AsInt64() != 8 || u.Lookup("$inc", "version").AsInt64() != 1 {
				t.Fatal(cmd)
			}
			if tc.want == "A" || tc.want == "P" {
				if !work.Lookup("available").Boolean() || u.Lookup("$unset", "statusBeforeSuppression").IsZero() {
					t.Fatal(cmd)
				}
			} else if work.Lookup("available").Boolean() || u.Lookup("$set", "statusBeforeSuppression").StringValue() == "" {
				t.Fatal(cmd)
			}
			if tc.name == "update reason" && (filter.Lookup("updatedDate").StringValue() != "stamp" || work.Lookup("attachmentReason").StringValue() != "B" || u.Lookup("$set", "statusBeforeSuppression").StringValue() != "P") {
				t.Fatal(cmd)
			}
		})
	}
}

func TestUnavailableNoticesExcludeResponsibleUsers(t *testing.T) {
	s := ModelStatus{Labels: map[string]string{"notification.kind.event-unavailable.message": "Closed {eventTitle}"}}
	row := bson.M{"creatorUserId": "admin", "title": " Match ", "admins": bson.A{"coach"}}
	event := s.notice("event", "e", row, "B", "A", nil, []string{"admin", "coach", "guest", "guest"})
	if event == nil || event.RecipientScope != "event-members" || event.Body != "Closed Match" || !slices.Equal(event.RecipientUserIDs, []string{"guest"}) {
		t.Fatal(event)
	}
	asset := s.notice("asset", "a", bson.M{"ownerUserId": "owner", "requests": bson.A{bson.M{"userId": "user"}, bson.M{"userId": "owner"}}}, "D", "A", nil, nil)
	if asset == nil || asset.RecipientScope != "asset-requesters" || !slices.Equal(asset.RecipientUserIDs, []string{"user"}) {
		t.Fatal(asset)
	}
}

func TestEventOccurrencesShareOneResponsibilityLookup(t *testing.T) {
	db := testdb.Offline(t,
		testdb.Rows("activityMembers", bson.M{"ownerType": "event", "ownerId": "removed", "userId": "admin", "role": "Member"}),
		testdb.Rows("events", bson.M{"sourceId": "series", "creatorUserId": "admin", "workspaceGroupId": "work", "status": "A"}, bson.M{"sourceId": "series", "creatorUserId": "admin", "workspaceGroupId": "work", "status": "A"}),
		testdb.Rows("activityMembers"), testdb.Rows("users", bson.M{"userId": "admin", "status": "A"}), testdb.Rows("assets"))
	s := ModelStatus{Outbox: jobs.Outbox{DB: db.DB, Routing: jobs.Routing{Workspaces: func(context.Context, *mongo.Database, []string) (map[string]jobs.Workspace, error) { return nil, nil }}}}
	got, err := s.Apply(t.Context(), []string{"admin"})
	if err != nil || len(db.Commands) != 5 || len(got.Events) != 2 || got.Events["removed"].Group != nil {
		t.Fatal(got, err, db.Commands)
	}
	ids, _ := db.Commands[2].Lookup("filter", "ownerId", "$in").Array().Values()
	if len(ids) != 1 || ids[0].StringValue() != "series" {
		t.Fatal(ids)
	}
}
