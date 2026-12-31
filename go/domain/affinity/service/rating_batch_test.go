package service

import (
	"github.com/fssrepository/myscoutee-backend/go/domain/affinity/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"slices"
	"testing"
)

func ratingBatch() rateBatch {
	users := map[string]bson.M{}
	for _, id := range []string{"a", "b", "c", "d"} {
		users[id] = bson.M{"userId": id}
	}
	return rateBatch{actor: "a", users: users, campaigns: map[string]bson.M{"camp": {"ownerUserId": "b"}}, bySync: map[string]bson.M{}, byKey: map[rateKey]bson.M{}}
}

func TestRateIdentityAndScope(t *testing.T) {
	q := dto.UserRateRecord{FromUserID: new("a"), ToUserID: new("b"), Mode: new("single")}
	if k := inputKey(q); k.owner != "a" || k.first != "b" || k.second != "" {
		t.Fatal(k)
	}
	q.OwnerUserID = new("b")
	if k := inputKey(q); k.owner != "b" || k.first != "a" {
		t.Fatal(k)
	}
	q.OwnerUserID = new("other")
	if inputKey(q) != (rateKey{}) {
		t.Fatal("unrelated owner accepted")
	}
	q.Mode = new("pair")
	if k := inputKey(q); k.first != "a" || k.second != "b" {
		t.Fatal(k)
	}
	for _, name := range []string{"missing owner", "missing target", "missing second", "invalid", "foreign", "block", "block second", "campaign pair", "wrong owner", "cross campaign", "foreign pair", "different mode", "different owner", "different target"} {
		t.Run(name, func(t *testing.T) {
			b := ratingBatch()
			k := rateKey{owner: "a", mode: "single", first: "b"}
			switch name {
			case "missing owner":
				delete(b.users, "a")
			case "missing target":
				delete(b.users, "b")
			case "missing second":
				k.mode = "pair"
				k.second = "x"
			case "invalid":
				k.first = ""
			case "foreign":
				k.owner = "c"
			case "block":
				b.users["a"]["blockedUserIds"] = bson.A{"b"}
			case "block second":
				k.mode = "pair"
				k.second = "c"
				b.users["a"]["blockedUserIds"] = bson.A{"c"}
			case "campaign pair":
				k.mode, k.second, k.campaign = "pair", "c", "camp"
			case "wrong owner":
				k.campaign = "other"
			case "cross campaign":
				b.bySync["s"] = bson.M{"campaignId": "camp"}
			case "foreign pair":
				k.mode, k.second = "pair", "c"
				b.bySync["s"] = ratePair("b", "c")
			case "different mode":
				b.bySync["s"] = ratePair("a", "b")
			case "different owner":
				b.bySync["s"] = rateSingle("c", "a")
			case "different target":
				b.bySync["s"] = rateSingle("b", "c")
			}
			if row, _ := b.normalize(q, k, "s", metAt); row != nil {
				t.Fatal(row)
			}
		})
	}
}

func TestRateDetailsAndBridges(t *testing.T) {
	for _, name := range []string{"encoding", "invalid", "wrong snapshot", "campaign", "own campaign", "single", "synced", "same", "rekey", "met", "paired", "creator", "received", "bridge", "unknown", "blocked", "self", "target", "blank", "partial"} {
		t.Run(name, func(t *testing.T) {
			b := ratingBatch()
			k := rateKey{owner: "a", mode: "single", first: "b"}
			q := dto.UserRateRecord{Rate: new(7.), DistanceMetersExact: new(int32(-5))}
			b.users["a"]["locationCoordinates"] = bson.M{"latitude": 1., "longitude": 2.}
			accepted := true
			switch name {
			case "encoding":
				q.RatingSnapshot = bson.M{"bad": make(chan bool)}
				accepted = false
			case "invalid":
				q.RatingSnapshot = bson.M{}
				accepted = false
			case "wrong snapshot", "campaign", "own campaign", "single":
				profile := "campaign"
				k.campaign = "camp"
				if name == "wrong snapshot" || name == "single" {
					profile = "dating"
					accepted = name == "single"
				}
				if name == "single" {
					k.campaign = ""
				}
				if name == "own campaign" {
					b.campaigns["camp"]["ownerUserId"] = "a"
				}
				criteria := bson.M{}
				for _, field := range ratingCriteria[profile] {
					criteria[field] = 7
				}
				q.RatingSnapshot = bson.M{"version": 1, "criteria": criteria, "average": 7, "profileType": profile}
			case "synced", "same", "rekey":
				r := rateSingle("a", "b")
				r["syncKey"], r["_id"], r["ratingSnapshots"] = "old", "id", bson.M{"a": bson.M{"version": 1}}
				b.bySync["s"] = r
				if name != "synced" {
					b.byKey[k] = r
				}
				if name == "rekey" {
					b.bySync["s"] = bson.M{"_id": "different"}
				}
			case "met":
				q.DisplayDirection = new("met")
				q.EventName = new("Walk")
			case "paired", "creator":
				k.mode, k.second = "pair", "c"
				if name == "paired" {
					q.SocialContext = new("separated-friends")
					b.byKey[k] = bson.M{"met": true}
				}
				if name == "creator" {
					k.first = "a"
					q.DisplayDirection = new("mutual")
				}
			case "received":
				q.DisplayDirection = new("received")
			case "partial":
				b.users["a"]["locationCoordinates"] = bson.M{"latitude": 1}
			default:
				q.SocialContext = new("friends-in-common")
				switch name {
				case "unknown":
					q.BridgeUserID = new("x")
					accepted = false
				case "blocked":
					q.BridgeUserID = new("c")
					b.users["c"]["blockedUserIds"] = bson.A{"a"}
					accepted = false
				case "self":
					q.BridgeUserID = new("a")
				case "target":
					q.BridgeUserID = new("b")
				case "bridge":
					q.BridgeUserID = new("c")
					q.BridgeCount = new(int32(0))
				}
			}
			row, _ := b.normalize(q, k, "s", metAt)
			if (row != nil) != accepted {
				t.Fatal(row)
			}
			if !accepted {
				return
			}
			if row["scoreGiven"] != 7. || row["distanceMetersExact"] != int32(0) || (row["ownerLocation"] != nil) != (name != "partial") {
				t.Fatal(row)
			}
			if name == "rekey" && row["syncKey"] != "old" || name == "bridge" && row["bridgeCount"] != int32(1) || name == "creator" && row["createdUser"] != "c" || name == "met" && row["eventName"] != "Walk" {
				t.Fatal(row)
			}
			if q.RatingSnapshot != nil && row["ratingSnapshots"].(bson.M)["a"] == nil {
				t.Fatal(row)
			}
		})
	}
}

func TestSyncRatingBatch(t *testing.T) {
	ctx := t.Context()
	viewer := bson.M{"userId": "a"}
	q := dto.UserRateRecord{ID: new("id"), FromUserID: new("a"), ToUserID: new("b"), Mode: new("single"), ScoreGiven: new(8.)}
	users := rateRows(viewer, bson.M{"userId": "b"}, bson.M{"userId": "outside", "workspaceGroupId": "different"})
	fail, none := testdb.Failure(), rateRows()
	sync := func(db *testdb.Mock, rates ...dto.UserRateRecord) (dto.UserRatesSyncResponse, int64, error) {
		return SyncRates(ctx, jobs.Outbox{DB: db.DB}, viewer, dto.UserRatesSyncRequest{Rates: rates}, nil)
	}
	if _, n, err := sync(testdb.Offline(t)); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if _, n, err := sync(testdb.Offline(t, fail), q); n != 0 || err == nil {
		t.Fatal(n, err)
	}
	if _, n, err := sync(testdb.Offline(t, users, none, fail), q); n != 0 || err == nil {
		t.Fatal(n, err)
	}
	invalid := dto.UserRateRecord{ID: new("bad")}
	if got, n, err := sync(testdb.Offline(t, users, none), invalid, dto.UserRateRecord{}); n != 0 || err != nil || !slices.Equal(got.FailedRateIDs, []string{"bad"}) {
		t.Fatal(got, n, err)
	}
	reverse := rateSingle("b", "a")
	reverse["met"], reverse["syncKey"], reverse["_id"] = true, "id", "original"
	own := rateSingle("a", "b")
	own["syncKey"] = "own"
	campaign := q
	campaign.CampaignID = new("camp")
	if _, err := loadBatch(ctx, testdb.Offline(t, users, fail).DB, viewer, []dto.UserRateRecord{campaign}); err == nil {
		t.Fatal("campaign load failed")
	}
	batch, err := loadBatch(ctx, testdb.Offline(t, users, rateRows(bson.M{"_id": "camp", "ownerUserId": "b"}), rateRows(own, reverse)).DB, viewer, []dto.UserRateRecord{campaign})
	if err != nil || batch.campaigns["camp"] == nil || batch.users["outside"] != nil || len(batch.byKey) != 1 {
		t.Fatal(batch, err)
	}
	for _, r := range []bson.M{reverse, own} {
		if r["met"] == true {
			r["scoreGiven"] = 0
			q.ScoreGiven = new(0.)
		} else {
			q.ID = new("own")
			q.ScoreGiven = new(8.)
		}
		db := ratingDB(t, users, rateRows(r))
		got, n, err := sync(db, q, q, invalid)
		if err != nil || n != 1 || len(got.SyncedRateIDs) != 2 || len(got.FailedRateIDs) != 1 {
			t.Fatal(got, n, err)
		}
	}
}
