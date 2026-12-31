package service

import (
	"math"
	"testing"
	"time"

	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func scoringUser() bson.M {
	return bson.M{"userId": "a", "city": "Town", "age": int64(30), "height": "180 cm", "headline": "At the lake", "languages": []string{"EN", "fr"},
		"profileDetails": bson.A{bson.M{"rows": bson.A{bson.M{}, bson.M{"labelKey": "interest", "value": "Music", "options": bson.A{"Jazz", 12}}}}},
		"impressions":    bson.M{"host": bson.M{"averageRating": 4, "peopleMet": 2, "totalEvents": 1, "repeatCount": 1, "personalityTraits": bson.A{bson.M{"label": "Calm", "percent": 70, "evidenceCount": 2}}}}}
}

func TestAbsoluteProfileScoring(t *testing.T) {
	for _, v := range []float64{math.NaN(), math.Inf(1)} {
		if number(v, 7) != 7 {
			t.Fatal(v)
		}
	}
	user := scoringUser()
	profile, details := userTokens(user)
	if !profile["user:language:en"] || !profile["user:headline:lake"] || profile["user:headline:at"] || len(details) != 2 {
		t.Fatal(profile, details)
	}
	if hostConfidence(user) != 465 || userAffinity(nil, nil, nil) != 2380 {
		t.Fatal(hostConfidence(user), userAffinity(nil, nil, nil))
	}
	exp := bson.A{bson.M{"type": "workspace", "title": "Developer", "org": "Team"}, bson.M{"type": "school", "title": "Science", "org": "College"}}
	tokens := experienceTokens(exp)
	if !tokens["profile.experience.workplace:team"] || !tokens["profile.experience.education:science"] {
		t.Fatal(tokens)
	}
	fail, none := testdb.Failure(), rateRows()
	for _, steps := range [][]bson.D{{fail}, {none, fail}} {
		if _, err := AbsoluteUser(t.Context(), testdb.Offline(t, steps...).DB, user); err == nil {
			t.Fatal("expected query error")
		}
	}
	base, err := AbsoluteUser(t.Context(), testdb.Offline(t, none, none).DB, user)
	if err != nil || base <= 0 {
		t.Fatal(base, err)
	}
	user["workspaceGroupId"] = groups.BaseIDs[1]
	db := testdb.Offline(t, rateRows(bson.M{"absolute": bson.M{"user": bson.M{"age": bson.M{"multiplier": 20}}}}), rateRows(bson.M{"entries": exp}))
	got, err := AbsoluteUser(t.Context(), db.DB, user)
	if err != nil || got != base+90+tokens.score()*97 || db.Commands[0].Lookup("filter", "key").StringValue() != groups.BaseIDs[1] {
		t.Fatal(got, base, err)
	}
}

func TestAssetBoostAndCapacity(t *testing.T) {
	ctx := t.Context()
	for _, args := range [][2]bson.M{{nil, {}}, {{}, nil}} {
		if a, b, err := AssetScores(ctx, nil, args[0], args[1]); err != nil || a != 0 || b != 0 {
			t.Fatal(a, b, err)
		}
	}
	owner := scoringUser()
	owner["workspaceGroupId"] = "custom"
	if _, _, err := AssetScores(ctx, testdb.Offline(t, testdb.Failure()).DB, bson.M{}, owner); err == nil {
		t.Fatal("missing workspace error")
	}
	delete(owner, "workspaceGroupId")
	owner["affinity"] = 10
	asset := bson.M{"capacityTotal": 3, "quantity": 1, "policies": bson.A{nil, bson.M{"required": true}, bson.M{}},
		"requests": bson.A{nil, bson.M{"status": "deleted"}, bson.M{"status": "accepted"}, bson.M{"status": "pending"}}, "createdDate": time.Now().UTC().Format(time.RFC3339)}
	a, b, err := AssetScores(ctx, testdb.Offline(t, rateRows()).DB, asset, owner)
	if err != nil || a <= 10 || b != 14+11+26+300+465*.25 {
		t.Fatal(a, b, err)
	}
}

func TestEventAffinityParticipants(t *testing.T) {
	ctx := t.Context()
	fail, none := testdb.Failure(), rateRows()
	members := rateRows(scoringUser(), bson.M{})
	exp := rateRows(bson.M{"userId": "a"})
	ids := []string{"a", "a"}
	for _, steps := range [][]bson.D{{fail}, {none, fail}, {none, members, fail}} {
		if _, _, err := EventScores(ctx, testdb.Offline(t, steps...).DB, nil, ids); err == nil {
			t.Fatal("query failure lost")
		}
	}
	if a, b, err := EventScores(ctx, testdb.Offline(t, none).DB, nil, nil); err != nil || a != 0 || b != 0 {
		t.Fatal(a, b, err)
	}
	event := bson.M{"title": "Party", "subEvents": bson.A{bson.M{"name": "Lunch"}}, "acceptedMembers": 2, "capacityTotal": 4}
	a, b, err := EventScores(ctx, testdb.Offline(t, none, members, exp).DB, event, ids)
	if err != nil || a <= 0 || b != 2*19+2*7+465*.25 {
		t.Fatal(a, b, err)
	}
	for _, found := range []bool{false, true} {
		db := testdb.Offline(t, none)
		if found {
			db = testdb.Offline(t, members, exp)
		}
		scores, err := scorePeople(ctx, db.DB, nil, nil, bson.M{"$in": bson.A{"g"}})
		if err != nil || (scores["a"].affinity > 0) != found {
			t.Fatal(scores, err)
		}
	}
	a, b = scoreEvent(nil, nil, []string{"unknown", "invalid"}, map[string]participantScore{"invalid": {affinity: math.Inf(1), host: math.Inf(1)}})
	if a != 0 || b != 0 {
		t.Fatal(a, b)
	}
}
