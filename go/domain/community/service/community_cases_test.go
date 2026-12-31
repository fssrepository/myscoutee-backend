package service

import (
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestCasesPageValidation(t *testing.T) {
	day := new("2026-03-01")
	for _, q := range []CaseQuery{{Status: "bad"}, {CaseType: "bad"}, {Cursor: "-1"}, {Cursor: "1000001"}, {Cursor: "bad"}, {RangeStart: day}, {RangeEnd: day},
		{RangeStart: new("bad"), RangeEnd: day}, {RangeStart: day, RangeEnd: new("bad")}, {RangeStart: day, RangeEnd: new("2026-02-28")}, {RangeStart: day, RangeEnd: new("2026-07-01")}} {
		if _, code := CasesPage(t.Context(), nil, "owner", q); code != 400 {
			t.Fatal(q, code)
		}
	}
	none, fail := communityRows(), testdb.Failure()
	for _, steps := range [][]bson.D{{fail}, {none, fail}, {none, none, fail}} {
		if _, code := CasesPage(t.Context(), testdb.Offline(t, steps...).DB, "owner", CaseQuery{}); code != 503 {
			t.Fatal(code)
		}
	}
}

func detailedCase() bson.M {
	row := communityCase()
	row["communityId"] = "g"
	row["memberStates"] = bson.M{"member": "invited", "bad": 1}
	row["support"] = bson.A{nil, bson.M{"accountId": "member", "secret": "omit"}}
	row["recommendations"] = bson.A{bson.M{"accountId": "owner", "providerAccountId": "member", "secret": "omit"}}
	row["offers"] = bson.A{bson.M{"_id": "o", "workPolicies": bson.A{bson.M{"id": "terms", "secret": "omit"}}}}
	row["boardTasks"] = bson.A{bson.M{"id": "a"}, bson.M{"id": "b", "offerIds": bson.A{"o"}}}
	row["attentionAccountIds"] = bson.A{"owner"}
	return row
}

func TestCasesPageSummaryAndPrivacy(t *testing.T) {
	ctx := t.Context()
	row := detailedCase()
	groups := communityRows(bson.M{"_id": "g", "name": "Group"})
	users := communityRows(bson.M{"userId": "owner", "name": "Owner", "images": bson.A{"image"}, "menuCounters": bson.M{"communityCases": 9, "communityCase_in_progress__meter_replacement": 5, "communityCase_invalid": 2}}, bson.M{"userId": "member", "name": "Other", "images": bson.A{}, "gender": "Woman"})
	db := testdb.Offline(t, communityRows(), communityRows(row), groups, users)
	got, code := CasesPage(ctx, db.DB, "owner", CaseQuery{Status: "in-progress", CaseType: "meter-replacement", Cursor: "1", PageSize: 2})
	if code != 200 || got["total"] != 5 || got["nextCursor"] != "2" || db.Commands[1].Lookup("skip").AsInt64() != 2 {
		t.Fatal(code, got)
	}
	item := got["items"].([]bson.M)[0]
	members := item["members"].([]bson.M)
	rec := item["recommendations"].([]bson.M)[0]
	if item["communityName"] != "Group" || item["unread"] != true || len(item["offers"].([]bson.M)) != 1 || members[0]["avatarUrl"] != "image" || members[1]["gender"] != "woman" || rec["providerName"] != "Other" || rec["recommenderName"] != "Owner" {
		t.Fatal(item)
	}
	change := CaseChange{Record: row, Conversation: caseConversation(row)}
	key, body, err := change.Snapshot()
	if err != nil || key != "case:1" || strings.Contains(body, "omit") || !strings.Contains(body, "terms") {
		t.Fatal(key, body, err)
	}
	got, code = change.Item(ctx, communityDB(t, groups, users).DB, "member")
	if code != 200 || len(got["offers"].([]bson.M)) != 0 || got["canReviewOffers"] != false {
		t.Fatal(got, code)
	}
	for _, q := range []CaseQuery{{Status: "active"}, {RangeStart: new("2026-01-01"), RangeEnd: new("2026-01-31")}} {
		got, code := CasesPage(ctx, communityDB(t, communityRows(), communityRows(row)).DB, "owner", q)
		if code != 200 || got["nextCursor"] != nil || q.RangeStart != nil && got["total"] != 1 {
			t.Fatal(code, got)
		}
	}
}

func TestCaseDetailAndTakeover(t *testing.T) {
	ctx := t.Context()
	found, fail, none := communityRows(detailedCase()), testdb.Failure(), communityRows()
	for _, tc := range []struct {
		actor string
		read  bool
		steps []bson.D
		want  int
	}{
		{"x", false, []bson.D{fail}, 503}, {"x", false, []bson.D{found, fail}, 503}, {"x", false, []bson.D{found, none}, 404},
		{"owner", true, []bson.D{found, fail}, 503}, {"owner", false, []bson.D{found, fail}, 503},
		{"owner", true, []bson.D{found, testdb.Written(1), found, none, none}, 200},
	} {
		if _, code := CaseDetail(ctx, testdb.Offline(t, tc.steps...).DB, tc.actor, "case", tc.read); code != tc.want {
			t.Fatal(code, tc.want)
		}
	}
	if got, code := caseDetailItem(ctx, nil, "x", bson.M{}); code != 200 || got["membershipStatus"] != nil {
		t.Fatal(code, got)
	}
	row := detailedCase()
	delete(row, "ownerAccountId")
	for _, tc := range []struct {
		actor, status string
		want          bool
	}{{"owner", "open", true}, {"member", "open", true}, {"owner", "trash", false}, {"other", "open", false}} {
		row["status"] = tc.status
		if got := caseItem(row, tc.actor, "", map[string]bson.M{"owner": {}}); got["canTakeOver"] != tc.want {
			t.Fatal(tc, got)
		}
	}
}
