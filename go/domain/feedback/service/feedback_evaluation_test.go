package service

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	changes "github.com/fssrepository/myscoutee-base/server/go/common/config/mongo"
	notify "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/api"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func (o *feedbackOutbox) EnqueueOnce(ctx context.Context, key string, i notify.NotificationIntent) (*notify.Receipt, error) {
	if key != i.Type+":"+i.EntityID {
		return nil, errors.New("bad notification key")
	}
	return o.Enqueue(ctx, i)
}
func evaluation(status string) bson.M {
	return bson.M{"_id": "review", "viewerAccountId": "me", "providerAccountId": "provider", "caseId": "case", "serviceId": "svc", "status": status, "counterState": bson.M{"revision": int32(2), "status": status, "reviewerProfileIds": bson.A{"profile"}}}
}
func updatedEvaluation(row bson.M) bson.D {
	return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: row}}
}

func TestEvaluationStats(t *testing.T) {
	for _, tc := range []struct {
		reply bson.D
		fail  bool
		count any
	}{
		{testdb.Failure(), true, nil},
		{testdb.Rows(evaluations), false, 0},
		{testdb.Rows(evaluations, bson.M{"count": 3, "average": 7.5, "quality": 9.0}), false, int32(3)},
	} {
		db := testdb.Offline(t, tc.reply)
		row, err := EvaluationStats(t.Context(), db.DB, "provider", []string{"blocked"})
		if (err != nil) != tc.fail || row["count"] != tc.count {
			t.Fatal(row, err)
		}
		if tc.count == int32(3) && row["criteria"].(bson.M)["quality"] != 9.0 {
			t.Fatal(row)
		}
		if db.Commands[0].Lookup("pipeline", "0", "$match", "viewerAccountId", "$nin", "0").StringValue() != "blocked" {
			t.Fatal(db.Commands)
		}
	}
	db := testdb.Offline(t, testdb.Rows(evaluations, bson.M{}))
	registry := bson.NewRegistry()
	bad := errors.New("invalid aggregate")
	registry.RegisterTypeDecoder(reflect.TypeFor[bson.M](), bson.ValueDecoderFunc(func(bson.DecodeContext, bson.ValueReader, reflect.Value) error { return bad }))
	if _, err := EvaluationStats(t.Context(), db.DB.Client().Database("test", options.Database().SetRegistry(registry)), "provider", nil); !errors.Is(err, bad) {
		t.Fatal(err)
	}
}

func TestRecoverEvaluationCounters(t *testing.T) {
	WatchEvaluationCounters(&changes.Changes{}, nil)
	prev := evaluation("pending")
	delete(prev, "counterState")
	row := testdb.Rows(evaluations, evaluation("pending"))
	work := testdb.Rows(evaluations, bson.M{"_id": "review"})
	old, profiles := testdb.Rows(evaluations, prev), testdb.Rows("users", bson.M{"userId": "profile"})
	empty, fail := testdb.Rows(evaluations), testdb.Failure()
	for _, tc := range []struct {
		steps         []bson.D
		retry, failed bool
	}{
		{[]bson.D{fail}, false, true},
		{[]bson.D{empty}, false, false},
		{[]bson.D{work, fail}, false, true},
		{[]bson.D{work, empty, empty}, false, false},
		{[]bson.D{work, row, fail}, false, true},
		{[]bson.D{work, row, work}, true, false},
		{[]bson.D{work, old, fail}, false, true},
		{[]bson.D{work, old, profiles, fail}, false, true},
		{[]bson.D{work, old, profiles, updatedEvaluation(nil), row, empty}, false, false},
		{[]bson.D{work, old, profiles, updatedEvaluation(evaluation("pending")), empty}, false, false},
	} {
		db := testdb.Offline(t, tc.steps...)
		start := time.Now()
		due, err := evaluationCounters(db.DB).Run(t.Context())
		if (err != nil) != tc.failed || due.IsZero() == tc.retry || len(db.Commands) != len(tc.steps) {
			t.Fatal(due, err, len(db.Commands), len(tc.steps))
		}
		if tc.retry && due.Before(start.Add(10*time.Second)) {
			t.Fatal(due)
		}
	}
}

func TestEvaluationValidation(t *testing.T) {
	valid := map[string]float64{"quality": 1, "value": 10, "communication": 4, "reliability": 7}
	for _, tc := range []struct {
		status, action string
		ratings        map[string]float64
		comment        *string
		want           int
	}{
		{"pending", "submit", nil, nil, 400},
		{"pending", "submit", valid, nil, 400},
		{"pending", "submit", valid, new(strings.Repeat("x", 161)), 400},
		{"feedbacked", "submit", valid, new("old"), 409},
		{"removed", "remove", nil, nil, 409},
		{"pending", "restore", nil, nil, 409},
		{"pending", "bad", nil, nil, 409},
	} {
		db := testdb.Offline(t, testdb.Rows(evaluations, evaluation(tc.status)))
		if code := EvaluationAction(t.Context(), db.DB, "me", "review", nil, EvaluationCommand{tc.action, tc.ratings, tc.comment}, nil); code != tc.want {
			t.Fatal(tc, code)
		}
	}
	for _, value := range []float64{0, 11, 1.5} {
		valid["quality"] = value
		db := testdb.Offline(t, testdb.Rows(evaluations, evaluation("pending")))
		if code := EvaluationAction(t.Context(), db.DB, "me", "review", nil, EvaluationCommand{"submit", valid, new("comment")}, nil); code != 400 {
			t.Fatal(code)
		}
	}
}

func TestEvaluate(t *testing.T) {
	fail := testdb.Failure()
	pending, removed := testdb.Rows(evaluations, evaluation("pending")), testdb.Rows(evaluations, evaluation("removed"))
	saved := updatedEvaluation(evaluation("feedbacked"))
	profiles := testdb.Rows("users", bson.M{"userId": "provider-profile"})
	for _, tc := range []struct {
		name, action string
		steps        []bson.D
		want         int
	}{
		{"lookup", "submit", []bson.D{fail}, 503},
		{"conflict", "remove", []bson.D{pending, updatedEvaluation(nil)}, 409},
		{"write", "restore", []bson.D{removed, fail}, 503},
		{"remove", "remove", []bson.D{pending, updatedEvaluation(evaluation("removed"))}, 200},
		{"restore", "restore", []bson.D{removed, updatedEvaluation(evaluation("pending"))}, 200},
		{"profiles", "submit", []bson.D{pending, saved, fail}, 503},
		{"delivery", "submit", []bson.D{pending, saved, profiles}, 503},
		{"no profiles", "submit", []bson.D{pending, saved, testdb.Rows("users")}, 200},
		{"submit", "submit", []bson.D{pending, saved, profiles}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			out := &feedbackOutbox{fail: tc.name == "delivery"}
			cmd := EvaluationCommand{tc.action, map[string]float64{"quality": 1, "value": 10, "communication": 4, "reliability": 7}, new("  comment  ")}
			if code := EvaluationAction(t.Context(), db.DB, "me", "review", nil, cmd, out); code != tc.want || len(db.Commands) != len(tc.steps) {
				t.Fatal(code, len(db.Commands))
			}
			if tc.name == "submit" {
				fields := db.Commands[1].Lookup("update", "$set").Document()
				if fields.Lookup("average").Double() != 5.5 || fields.Lookup("comment").StringValue() != "comment" || fields.Lookup("counterState", "revision").Int64() != 3 || fields.Lookup("counterState", "pending", "2", "deltas", "feedback").AsInt64() != -1 {
					t.Fatal(fields)
				}
				if len(out.intents) != 1 || !slices.Equal(out.intents[0].RecipientUserIDs, []string{"provider-profile"}) {
					t.Fatal(out.intents)
				}
			}
		})
	}
}

func TestEvaluationWindow(t *testing.T) {
	base := bson.M{"userId": "profile", "accountUserId": "me", "workspaceGroupId": "myscoutee-community"}
	custom := bson.M{"userId": "local", "accountUserId": "me", "workspaceGroupId": "local-group"}
	for _, tc := range []struct {
		profile  bson.M
		campaign string
		steps    []bson.D
		want     int
	}{
		{base, "campaign", nil, 0},
		{bson.M{"workspaceGroupId": "myscoutee-work"}, "", nil, 0},
		{custom, "", []bson.D{testdb.Rows("communityGroups")}, 0},
		{custom, "", []bson.D{testdb.Failure()}, 503},
	} {
		got, _, total, status := evaluationWindow(t.Context(), testdb.Offline(t, tc.steps...).DB, tc.profile, nil, tc.campaign, "pending", 0, 10)
		if status != tc.want || len(got) != 0 || total != 0 {
			t.Fatal(got, status)
		}
	}
	space := testdb.Rows("communityGroups", bson.M{"policy": bson.M{"workspace": true}})
	member := testdb.Rows("activityMembers", bson.M{"status": "accepted"})
	profiles := testdb.Rows("users", base)
	accounts := testdb.Rows("users", bson.M{"userId": "me", "name": "Owner", "menuCounters": bson.M{"feedbackEvaluation_received": 2}}, bson.M{"userId": "provider", "name": "Provider"})
	other := evaluation("feedbacked")
	other["_id"], other["serviceId"] = "missing", "hidden"
	own := evaluation("feedbacked")
	own["providerAccountId"], own["viewerAccountId"] = "me", "provider"
	listings := testdb.Rows(evaluations, own, other)
	offerings := testdb.Rows("serviceOfferings", bson.M{"_id": "svc", "title": "Service", "imageUrls": bson.A{"first"}})
	steps := []bson.D{space, space, member, profiles, hiddenIDs("profile2"), hiddenIDs("hidden-account"), listings, accounts, testdb.Rows(evaluations), offerings}
	for i := 4; i < len(steps); i++ {
		replies := slices.Clone(steps)
		replies[i] = testdb.Failure()
		db := testdb.Offline(t, replies...)
		if _, _, _, code := evaluationWindow(t.Context(), db.DB, custom, nil, "", "own-events", 2, 3); code != 503 || len(db.Commands) != i+1 {
			t.Fatal(i, code, len(db.Commands))
		}
	}
	db := testdb.Offline(t, steps...)
	got, counts, total, status := evaluationWindow(t.Context(), db.DB, custom, nil, "", "own-events", 2, 3)
	if status != 0 || total != 2 || counts["received"] != 2 || len(got) != 2 || got[0]["serviceImageUrl"] != "first" || got[1]["serviceImageUrl"] != nil || got[0]["providerName"] != "Owner" {
		t.Fatal(status, got, counts)
	}
	if cmd := db.Commands[6]; cmd.Lookup("skip").AsInt64() != 2 || cmd.Lookup("limit").AsInt64() != 3 || cmd.Lookup("filter", "viewerAccountId", "$nin", "0").StringValue() != "hidden-account" {
		t.Fatal(cmd)
	}
	db = testdb.Offline(t, space, member, profiles, accounts)
	got, _, total, status = evaluationWindow(t.Context(), db.DB, base, nil, "", "own-events", 0, 0)
	if status != 0 || len(got) != 0 || total != 2 || len(db.Commands) != 4 {
		t.Fatal(status, got, total)
	}
}

func TestEvaluationSnapshot(t *testing.T) {
	for _, invalid := range []string{"{", "{}", `{"id":"case","baseGroupId":"other"}`} {
		if _, err := PrepareSnapshot(t.Context(), nil, invalid, nil); err == nil {
			t.Fatal(invalid)
		}
	}
	if n, err := PrepareSnapshot(t.Context(), nil, `{"id":"case","baseGroupId":"myscoutee-community"}`, nil); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	const snapshot = `{"id":"case","baseGroupId":"myscoutee-community","ownerAccountId":"provider","participantAccountIds":["provider","me","left","helper"],"memberStates":{"left":"removed"},"support":[{"accountId":"left","status":"accepted"},{"accountId":"absent","status":"pending"},{"accountId":"provider","status":"accepted","serviceId":"svc"},{"accountId":"helper","status":"pending"}]}`
	users := testdb.Rows("users", bson.M{"accountUserId": "me", "userId": "profile"})
	row := testdb.Rows(evaluations, evaluation("pending"))
	created := bson.D{{Key: "ok", Value: 1}, {Key: "n", Value: 1}, {Key: "upserted", Value: bson.A{bson.M{"index": 0, "_id": "review"}}}}
	fail := testdb.Failure()
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		n      int
		failed bool
	}{
		{"profiles", []bson.D{fail}, 0, true},
		{"insert", []bson.D{users, fail}, 0, true},
		{"receipt", []bson.D{users, created, fail}, 1, true},
		{"delivery", []bson.D{users, created, row}, 1, true},
		{"exists", []bson.D{testdb.Rows("users"), testdb.Written(1), row}, 0, false},
		{"ready", []bson.D{users, created, row}, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			out := &feedbackOutbox{fail: tc.name == "delivery"}
			n, err := PrepareSnapshot(t.Context(), db.DB, snapshot, out)
			if (err != nil) != tc.failed || n != tc.n || len(db.Commands) != len(tc.steps) {
				t.Fatal(n, err, len(db.Commands))
			}
			if tc.name == "ready" {
				fields := db.Commands[1].Lookup("updates", "0", "u", "$setOnInsert").Document()
				if fields.Lookup("viewerAccountId").StringValue() != "me" || fields.Lookup("providerAccountId").StringValue() != "provider" || len(out.intents) != 1 || out.intents[0].Type != "feedback-evaluation-ready" {
					t.Fatal(fields, out.intents)
				}
			}
		})
	}
}
