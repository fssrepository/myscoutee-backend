package service

import (
	"errors"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"reflect"
	"slices"
	"testing"
	"time"

	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type communitySubscriptions map[string]changes.Subscription

func (s communitySubscriptions) Watch(sub changes.Subscription) { s[sub.Name] = sub }
func communityValue(v any) bson.D                               { return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: v}} }
func communityRaw(t *testing.T, row bson.M) bson.Raw {
	t.Helper()
	raw, err := bson.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func TestCommunityTaskCounterAudience(t *testing.T) {
	a := audience{id: "g", accepted: []bson.M{{"userId": "admin", "role": "Admin"}, {"userId": "member"}, {"userId": "other"}}}
	for _, tc := range []struct {
		row    bson.M
		bucket string
		count  int
	}{
		{bson.M{"ownerAccountId": "owner"}, "paused", 1},
		{bson.M{"communityId": "g", "deleted": true, "audienceAll": true}, "trash", 3},
		{bson.M{"communityId": "g", "enabled": true, "audienceAccountIds": bson.A{"member"}}, "active", 2},
	} {
		got, err := a.contribution(t.Context(), nil, scheduled, tc.row)
		if err != nil || got.bucket != "communityTask_"+tc.bucket || len(got.visible) != tc.count {
			t.Fatal(got, err)
		}
	}
	a.id = groups.BaseIDs[1]
	a.admins = []string{"admin"}
	for _, kind := range []string{cases, scheduled} {
		got, err := a.contribution(t.Context(), nil, kind, bson.M{"communityId": a.id})
		if err != nil || len(got.visible) != 0 {
			t.Fatal(got, err)
		}
	}
}

func TestVoteCounterEligibilityAndExpiry(t *testing.T) {
	ctx := t.Context()
	a := audience{id: "g", accepted: []bson.M{{"userId": "a", "role": "Admin", "votingEligible": true}, {"userId": "b", "votingEligible": true}, {"userId": "c"}}}
	users := communityRows(bson.M{"userId": "p", "accountUserId": "a"}, bson.M{"userId": "q", "accountUserId": "b"}, bson.M{"userId": "r", "accountUserId": "c"})
	for _, tc := range []struct {
		state, deadline string
		closed          any
	}{{"draft", "", nil}, {"published", "", nil}, {"published", "2099-01-01T00:00:00Z", "closed"}, {"published", "2001-01-01T00:00:00Z", nil}} {
		db := testdb.Offline(t, users)
		got, err := a.voteContribution(ctx, db.DB, bson.M{"status": tc.state, "voting": true, "deadlineIso": tc.deadline, "closedAtIso": tc.closed})
		if err != nil || len(got.eligible) != 0 || got.expires != nil {
			t.Fatal(got, err)
		}
	}
	vote := bson.M{"_id": "v", "status": "published", "version": int64(1), "voting": true, "deadlineIso": "2099-01-01T00:00:00Z", "ballots": bson.A{bson.M{"voterAccountId": "b"}}}
	c, err := a.contribution(ctx, testdb.Offline(t, users).DB, announcements, vote)
	if err != nil || len(c.eligible) != 1 || !c.eligible["p"] || c.expires != vote["deadlineIso"] {
		t.Fatal(c, err)
	}
	state := c.state(announcements, vote, nil)
	if len(state["pending"].(bson.A)) != 3 || c.state(announcements, vote, state) != nil {
		t.Fatal(state)
	}
	vote["version"] = int64(2)
	if c.state(announcements, vote, state) == nil {
		t.Fatal("version change ignored")
	}
	vote["version"] = int64(1)
	c.expires = "changed"
	if c.state(announcements, vote, state) == nil {
		t.Fatal("deadline change ignored")
	}
	c.eligible = nil
	delete(c.visible, "q")
	delta := c.state(announcements, vote, state)
	if len(delta["pending"].(bson.A)) != 2 {
		t.Fatal(delta)
	}
}

func TestCounterRecoverySubscriptions(t *testing.T) {
	none, fail := communityRows(), testdb.Failure()
	broken := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(1), "ns": "test.serviceCases", "firstBatch": bson.A{}}}}
	deadline := func(at string) bson.D { return communityRows(bson.M{"voteCounters": bson.M{"expiresAtIso": at}}) }
	const when = "2099-01-01T00:00:00Z"
	item := communityRows(bson.M{"_id": "item", "communityId": "g"})
	for _, tc := range []struct {
		name, key string
		steps     []bson.D
		fail, due bool
	}{
		{"find", "CommunityCaseCounterWork", []bson.D{fail}, true, false},
		{"cursor", "CommunityCaseCounterWork", []bson.D{broken, fail, testdb.Written(1)}, true, false},
		{"retry", "CommunityCaseCounterWork", []bson.D{item, fail}, false, true},
		{"task failure", "CommunityTaskCounterWork", []bson.D{item, fail}, true, false},
		{"empty", "CommunityTaskCounterWork", []bson.D{none}, false, false},
		{"saved", "CommunityCaseCounterWork", []bson.D{communityRows(communityCase())}, false, false},
		{"expired", "CommunityVoteCounters", []bson.D{none, fail}, true, false},
		{"no deadline", "CommunityVoteCounters", []bson.D{none, none}, false, false},
		{"invalid", "CommunityVoteCounters", []bson.D{none, deadline("bad")}, false, false},
		{"future", "CommunityVoteCounters", []bson.D{none, deadline(when)}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			subs := communitySubscriptions{}
			WatchCommunityCounters(subs, db.DB)
			next, err := subs[tc.key].Run(t.Context())
			if (err != nil) != tc.fail || next.IsZero() == tc.due || tc.name == "future" && next.UTC().Format(time.RFC3339) != when {
				t.Fatal(next, err)
			}
		})
	}
	for _, tc := range []struct {
		steps []bson.D
		fail  bool
	}{
		{[]bson.D{fail}, true}, {[]bson.D{none, fail}, true}, {[]bson.D{none, item, fail}, true},
		{[]bson.D{none, item, communityValue(bson.M{"_id": "item"}), none, none}, false},
		{[]bson.D{none, broken, fail, testdb.Written(1)}, true}, {[]bson.D{none, none, none, none}, false},
	} {
		if err := GroupAdminsChanged(t.Context(), testdb.Offline(t, tc.steps...).DB, "g"); (err != nil) != tc.fail {
			t.Fatal(err)
		}
	}
}

func TestSyncCommunityCounters(t *testing.T) {
	none, fail := communityRows(), testdb.Failure()
	task := bson.M{"_id": "t", "version": int64(1), "communityId": "g"}
	retry := []bson.D{communityValue(nil), communityRows(task)}
	admin := audience{id: "g", accepted: []bson.M{{"role": "Admin", "userId": "a"}}}
	current := bson.M{"_id": "v", "version": int64(1), "voteCounters": bson.M{"recipients": bson.M{}}}
	pending := bson.M{"_id": "t", "counterState": bson.M{"pending": bson.A{bson.M{}}}}
	for _, tc := range []struct {
		name, kind string
		row        bson.M
		a          *audience
		steps      []bson.D
		fail       bool
	}{
		{"pending", scheduled, pending, nil, nil, true},
		{"audience", scheduled, task, nil, []bson.D{fail}, true},
		{"projection", announcements, current, &admin, []bson.D{fail}, true},
		{"write", scheduled, task, &audience{}, []bson.D{fail}, true},
		{"deleted", scheduled, task, &audience{}, []bson.D{communityValue(nil), none}, false},
		{"reload", scheduled, task, &audience{}, []bson.D{communityValue(nil), fail}, true},
		{"conflicts", scheduled, task, &audience{}, slices.Repeat(retry, 8), true},
		{"retry", scheduled, task, &audience{}, slices.Concat(retry, []bson.D{communityValue(task)}), false},
		{"first vote", announcements, task, nil, []bson.D{none, communityValue(current)}, false},
		{"old vote", announcements, current, nil, []bson.D{communityValue(current)}, false},
		{"no change", cases, bson.M{"counterState": bson.M{}}, &audience{}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			err := syncContributionRecord(t.Context(), db.DB, tc.kind, tc.row, communityRaw(t, tc.row), tc.a)
			if (err != nil) != tc.fail || len(db.Commands) != len(tc.steps) {
				t.Fatal(err, len(db.Commands))
			}
			if tc.name == "old vote" && db.Commands[0].Lookup("query", "voteCounters.recipients").Type != bson.TypeEmbeddedDocument {
				t.Fatal(db.Commands)
			}
		})
	}
	reg := bson.NewRegistry()
	want := errors.New("bad record")
	reg.RegisterTypeDecoder(reflect.TypeFor[bson.M](), bson.ValueDecoderFunc(func(bson.DecodeContext, bson.ValueReader, reflect.Value) error { return want }))
	db := testdb.Offline(t, communityRows(task)).DB.Client().Database("test", options.Database().SetRegistry(reg))
	if _, err := recoverCounters(t.Context(), db, scheduled); !errors.Is(err, want) {
		t.Fatal(err)
	}
}

func TestSaveVersionedCommunityCounter(t *testing.T) {
	fail, ok := testdb.Failure(), testdb.Written(1)
	change := bson.M{"userId": "u", "workspaceGroupId": "w", "sourceKey": "case-a", "revision": int32(1), "deltas": bson.M{"communityCases": 1}}
	old := bson.M{"_id": "a", "version": int32(1), "counterState": bson.M{"pending": bson.A{change}}}
	batch := communityRaw(t, old).Lookup("counterState", "pending")
	stored := communityRows(bson.M{"_id": "a", "counterState": bson.M{"pending": batch}})
	for _, tc := range []struct {
		name   string
		prev   bson.M
		steps  []bson.D
		status int
	}{
		{"removed", old, []bson.D{communityRows()}, 409},
		{"read", old, []bson.D{fail}, 503},
		{"apply", old, []bson.D{stored, fail}, 503},
		{"cleared", old, []bson.D{stored, ok, ok, ok}, 200},
		{"version", bson.M{"version": "invalid"}, nil, 409},
		{"update", bson.M{"version": int64(2)}, []bson.D{fail}, 503},
		{"conflict", bson.M{"version": int64(2)}, []bson.D{testdb.Written(0)}, 409},
		{"duplicate", nil, []bson.D{testdb.DuplicateKey()}, 409},
		{"unencodable", nil, nil, 503},
		{"recipient", nil, []bson.D{ok, fail}, 503},
		{"projection", nil, []bson.D{fail}, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			row := bson.M{"_id": "a"}
			kind, a := cases, audience{}
			switch tc.name {
			case "unencodable":
				row["extra"] = make(chan int)
			case "recipient":
				row["participantAccountIds"] = bson.A{"u"}
			case "projection":
				kind = announcements
				a.accepted = []bson.M{{"role": "Admin", "userId": "u"}}
			}
			raw, status := saveCommunityRecord(t.Context(), db.DB, kind, row, tc.prev, a)
			if status != tc.status || len(db.Commands) != len(tc.steps) {
				t.Fatal(status, len(db.Commands))
			}
			if status == 200 && (raw.Lookup("version").Int64() != 2 || db.Commands[1].Lookup("updates", "0", "q", "workspaceGroupId").StringValue() != "w" || !db.Commands[2].Lookup("updates", "0", "q", "counterState.pending").Equal(batch)) {
				t.Fatal(raw, db.Commands)
			}
		})
	}
	a := contribution{admins: []string{"new"}}
	if a.state(cases, nil, bson.M{"admins": bson.A{"old"}}) == nil || a.state(announcements, nil, nil) == nil || revision(nil) != 0 {
		t.Fatal("missing initial or changed state")
	}
}
