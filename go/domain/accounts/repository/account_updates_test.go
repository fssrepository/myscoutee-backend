package repository

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestMenuReceipt(t *testing.T) {
	delta := bson.M{"unread": -1}
	large := bson.M{}
	for i := range 65 {
		large[fmt.Sprintf("c%d", i)] = 1
	}
	for _, tc := range []struct {
		id, source string
		revision   int64
		fields     bson.M
	}{
		{"u", "a.b", 1, delta}, {"u", "source", 0, delta}, {"", "source", 1, delta}, {"u", "source", 1, nil}, {"u", "source", 1, large}, {"u", "source", 1, bson.M{"$bad": 1}},
	} {
		if err := ApplyMenuChange(t.Context(), nil, tc.id, nil, tc.source, tc.revision, tc.fields); err == nil {
			t.Fatal(tc)
		}
	}
	db := testdb.Offline(t, testdb.Written(1), testdb.Written(0), testdb.Rows("users", bson.M{}), testdb.Failure())
	for revision := int64(1); revision <= 3; revision++ {
		if err := ApplyMenuChange(t.Context(), db.DB, "u", new("g"), "source", revision, delta); (err != nil) != (revision == 3) {
			t.Fatal(revision, err)
		}
	}
	const marker = "menuCounterVersions.source"
	first := db.Commands[0].Lookup("updates", "0").Document()
	second := db.Commands[1].Lookup("updates", "0").Document()
	if first.Lookup("q", marker, "$exists").Boolean() || second.Lookup("q", marker).AsInt64() != 1 || second.Lookup("u", "$set", marker).AsInt64() != 2 || second.Lookup("u", "$inc", "menuCounters.unread").AsInt64() != -1 || db.Commands[2].Lookup("filter", marker, "$gte").AsInt64() != 2 {
		t.Fatal(db.Commands)
	}
}

func TestFeedbackReceipt(t *testing.T) {
	id := strings.Repeat("a", 32)
	for _, row := range []bson.M{nil, {"id": id}, {"id": id, "deltas": bson.M{"u": 3}}, {"id": id, "deltas": bson.M{"u": bson.M{"pending": 1.5}}}} {
		if err := ApplyFeedbackReceipt(t.Context(), nil, row); err == nil {
			t.Fatal(row)
		}
	}
	db := testdb.Offline(t, testdb.Written(1), testdb.Failure())
	change := bson.M{"id": id, "deltas": bson.M{"u": bson.M{"pending": -1, "feedbacked": int32(2), "removed": int64(1)}}}
	for i := range 2 {
		if err := ApplyFeedbackReceipt(t.Context(), db.DB, change); (err != nil) != (i == 1) {
			t.Fatal(i, err)
		}
	}
	update := db.Commands[0].Lookup("updates", "0").Document()
	marker := "feedbackCounterReceipts." + id
	counts := update.Lookup("u", "0", "$set", "activities", "$mergeObjects", "1", "feedbackCounts").Document()
	if !update.Lookup("q", marker, "$ne").Boolean() || !update.Lookup("u", "1", "$set", marker).Boolean() || counts.Lookup("pending", "$max", "1", "$add", "1").AsInt64() != -1 || counts.Lookup("ownEvents", "$max", "1", "$add", "1").AsInt64() != 0 {
		t.Fatal(update)
	}
}

func TestPreferenceWrites(t *testing.T) {
	p := &dto.UserGameFilterPreferences{
		AgeMin: new(int32(24)), Languages: []string{" en ", " "},
		CampaignKind: "business", CampaignCategory: "technology",
	}
	if SavePreferences(t.Context(), nil, "", p) != nil || InitializePreferences(t.Context(), nil, "u", nil) != nil {
		t.Fatal("empty input")
	}
	db := testdb.Offline(t, testdb.Written(1), testdb.Written(1), testdb.Rows("userFilterPreferences"), testdb.Rows("userFilterPreferences", bson.M{
		"languages": bson.A{" hu "}, "campaignKind": "business", "campaignCategory": "technology",
	}))
	if err := InitializePreferences(t.Context(), db.DB, "u", p); err != nil {
		t.Fatal(err)
	}
	if err := SavePreferences(t.Context(), db.DB, "u", p); err != nil {
		t.Fatal(err)
	}
	for i, key := range []string{"$setOnInsert", "$set"} {
		op := db.Commands[i].Lookup("updates", "0").Document()
		fields := op.Lookup("u", key).Document()
		created := op.Lookup("u", "$setOnInsert").Document()
		if !op.Lookup("upsert").Boolean() || op.Lookup("q", "userId").StringValue() != "u" || created.Lookup("syncKey").StringValue() == "" || created.Lookup("createdDate").StringValue() != fields.Lookup("updatedDate").StringValue() || fields.Lookup("updatedUser").StringValue() != "u" || fields.Lookup("languages", "0").StringValue() != "en" || fields.Lookup("ageMin").AsInt64() != 24 || fields.Lookup("ageMax").Type != bson.TypeNull || fields.Lookup("interests").Type != bson.TypeArray {
			t.Fatal(op)
		}
		if fields.Lookup("campaignKind").StringValue() != p.CampaignKind || fields.Lookup("campaignCategory").StringValue() != p.CampaignCategory {
			t.Fatal(fields)
		}
		if i == 0 && op.Lookup("u", "$set").Type != 0 || i == 1 && (created.Lookup("languages").Type != 0 || fields.Lookup("createdUser").Type != 0) {
			t.Fatal(op)
		}
	}
	if row, err := Preferences(t.Context(), db.DB, "u"); err != nil || row != nil {
		t.Fatal(row, err)
	}
	if row, err := Preferences(t.Context(), db.DB, "u"); err != nil || !slices.Equal(row.Languages, []string{"hu"}) || row.CampaignKind != p.CampaignKind || row.CampaignCategory != p.CampaignCategory {
		t.Fatal(row, err)
	}
}
