package service

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"github.com/fssrepository/myscoutee-base/server/go/domain/platform/config"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestImpressionTraits(t *testing.T) {
	var s scores
	if s.seed(bson.M{"traitLabel": "creative-soul"}, nil) || s[4].score != 49 {
		t.Fatal(s)
	}
	var badges scores
	if !badges.seed(nil, bson.M{"personalityBadges": bson.A{"The Social Charmer 62%", "communication", "unknown"}}) || badges[0].score != 63 {
		t.Fatal(badges)
	}
	const first = "2026-04-01T00:00:00Z"
	const last = "2026-05-01T00:00:00Z"
	u := bson.M{"impressions": bson.M{"host": bson.M{"unreadCount": 2, "personalityTraits": bson.A{bson.M{"id": "EMPATH", "percent": 31, "lastRatedAtIso": first}, bson.M{"id": "bogus"}}}}}
	answers := testdb.Rows("feedbackAnswers",
		bson.M{"kind": "EVENT", "personalityTraitIds": bson.A{"empath", "unknown"}, "tags": bson.A{"attendee trust"}, "submittedAtIso": last},
		bson.M{"kind": "event", "tags": bson.A{"empath"}, "submittedAtIso": first},
		bson.M{"kind": "attendee", "secondaryValue": "ok"})
	out, err := impressions(t.Context(), testdb.Offline(t, answers).DB, u)
	if err != nil || out["member"] == nil || doc(out["host"])["unreadCount"] != 2 {
		t.Fatal(out, err)
	}
	traits := list(doc(out["host"])["personalityTraits"])
	if len(traits) != 1 || doc(traits[0])["percent"] != 100 || doc(traits[0])["lastRatedAtIso"] != last || doc(traits[0])["evidenceCount"] != 2 {
		t.Fatal(traits)
	}
	if _, err := impressions(t.Context(), brokenAccountRow(t, answers), u); err == nil {
		t.Fatal("expected invalid feedback")
	}
}

func TestRealtimeChanges(t *testing.T) {
	if len(moduleCounters(nil, nil, nil)) != 0 {
		t.Fatal("absent user")
	}
	u := bson.M{"userId": "a:b", "paymentSpentTotals": bson.M{" eur ": 3.456, "!xx": int64(10), "xx": 5, "USD": int64(2)}, "paymentIncomeTotals": bson.M{"HUF": int32(-2)}, "impressions": bson.M{"host": bson.M{"averageRating": 4.3, "personalityTraits": bson.A{false, bson.M{"id": "t"}}}, "member": bson.M{"averageRating": int64(2)}}}
	totals, hash := paymentTotals(u)
	if !reflect.DeepEqual(totals["outgoing"], map[string]float64{"EUR": 3.46, "USD": 2}) || !reflect.DeepEqual(totals["incoming"], map[string]float64{"HUF": 0}) {
		t.Fatal(totals)
	}
	menu := ChatCounters(u)
	cursor := realtimeCursor(u, menu, "", hash)
	if !strings.HasPrefix(cursor, "a%3Ab:") || realtimeCursor(u, menu, cursor, hash) != cursor || menu["impressionsHostChanged"] != false || menu["impressionsMemberChanged"] != false {
		t.Fatal(menu, cursor)
	}
	doc(doc(u["impressions"])["host"])["averageRating"] = 4.6
	if realtimeCursor(u, menu, cursor, hash) == cursor || menu["impressionsHostChanged"] != true || menu["impressionsMemberChanged"] != false {
		t.Fatal(menu)
	}
}

func TestRealtime(t *testing.T) {
	if out, err := Realtime(t.Context(), base.Accounts{}, &base.Principal{}, ""); out != nil || err != nil {
		t.Fatal(out, err)
	}
	snapshot := func(u bson.M, failAt int) (bson.M, []string, error) {
		db := testdb.Offline(t)
		var calls []string
		db.Respond = func(cmd string, body bson.M) bson.D {
			coll := body[cmd].(string)
			calls = append(calls, coll)
			if len(calls) == failAt {
				return testdb.Failure()
			}
			if coll == "users" && len(calls) == 1 && u["accountUserId"] == "parent" {
				return accountRows(bson.M{"userId": "parent"})
			}
			if cmd == "distinct" {
				return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{}}}
			}
			return testdb.Rows(coll)
		}
		a := base.Accounts{Config: &config.Runtime{}}
		a.DB = db.DB
		p := &base.Principal{User: u}
		p.UserID = text(u, "userId")
		out, err := Realtime(t.Context(), a, p, "")
		return out, calls, err
	}
	for _, u := range []bson.M{{"userId": "normal"}, {"userId": "admin-demo-noel"}, {"userId": "admin-demo-ava"}, {"userId": "u", "statusText": "Admin Workspace", "accountUserId": "missing"}} {
		out, _, err := snapshot(u, 0)
		if err != nil || out["accountCounters"] != nil || (out["contentModeration"] == nil) != (u["userId"] == "normal") || out["paymentSummaryCurrency"] != "EUR" {
			t.Fatal(u, out, err)
		}
	}
	u := bson.M{"userId": "u", "hostTier": "Admin", "accountUserId": "parent", "workspaceGroupId": "custom", "following": bson.M{"organizerIds": bson.A{"friend"}}, "feedCounters": bson.M{"revision": 3}, "summaryCurrency": "USD"}
	out, calls, err := snapshot(u, 0)
	if err != nil || out["accountCounters"] == nil || doc(out["feedCounters"])["revision"] != 3 || out["paymentSummaryCurrency"] != "USD" {
		t.Fatal(out, calls, err)
	}
	for i, coll := range calls {
		if _, got, err := snapshot(u, i+1); err == nil || !slices.Equal(got, calls[:i+1]) {
			t.Errorf("%d %s: %v %v", i, coll, got, err)
		}
	}
}
