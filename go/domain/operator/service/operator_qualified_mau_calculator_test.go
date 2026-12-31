package service

import (
	"slices"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func opRows(rows ...bson.M) bson.D { return testdb.Rows("data", rows...) }
func evidenceRows(rows ...bson.M) []bson.D {
	none := opRows()
	users := make([]bson.M, len(rows))
	for i, r := range rows {
		users[i] = bson.M{"userId": r["userId"]}
	}
	return []bson.D{opRows(rows...), none, none, none, none, none, opRows(users...)}
}
func mauAction(user, source, at string) bson.M {
	return bson.M{"userId": user, "actionType": "rate", "sourceId": source, "occurredAt": at}
}
func TestQualifiedMAUWindow(t *testing.T) {
	ctx := t.Context()
	const start = "2025-01-30T00:00:00Z"
	const end = "2025-03-01T00:00:00Z"
	if _, err := CalculateQualifiedMAU(ctx, nil, "2025", false); err == nil {
		t.Fatal("accepted invalid month")
	}
	for _, row := range []bson.M{mauAction(" ", "1", start), mauAction("a", "", start), mauAction("a", "1", "unknown"), mauAction("a", "1", "2025-01-29T23:59:59Z"), mauAction("a", "1", end)} {
		db := testdb.Offline(t, evidenceRows(row)...)
		if _, err := CalculateQualifiedMAU(ctx, db.DB, "2025-02", false); err == nil || err.Error() != "invalid qmau evidence" {
			t.Fatal(row, err)
		}
	}
	rows := evidenceRows(mauAction("a", "1", start), mauAction("a", "2", "2025-01-31T01:00:00+02:00"), mauAction("b", "3", start), mauAction("b", "4", "2025-02-28T23:59:59Z"))
	var hash string
	for _, withIDs := range []bool{false, true} {
		db := testdb.Offline(t, rows...)
		got, err := CalculateQualifiedMAU(ctx, db.DB, "2025-02", withIDs)
		if err != nil || got.QualifiedMAUCount != 1 || got.ActionCount != 2 || got.ActionCounts["rate"] != 2 || !strings.HasPrefix(got.WindowStart, "2025-01-30T00:00:00") || !strings.HasPrefix(got.WindowEnd, "2025-03-01T00:00:00") || !strings.HasPrefix(got.CommitmentHash, "sha256:") {
			t.Fatal(got, err)
		}
		if withIDs {
			if !slices.Equal(got.QualifiedUserIDs, []string{"b"}) || got.CommitmentHash != hash {
				t.Fatal(got)
			}
		} else if got.QualifiedUserIDs != nil {
			t.Fatal("unexpected user IDs")
		}
		hash = got.CommitmentHash
	}
}
