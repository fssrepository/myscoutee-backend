package service

import (
	"context"
	"strings"
	"testing"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/groups/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func validSave() dto.Save {
	return dto.Save{Name: " Group ", Category: "sport", Visibility: "public", Policy: &dto.GroupPolicy{RequiredFields: []string{"profile.name", "profile.name"}, Policies: []*shared.PolicyItem{nil, {ID: new("policy")}}}}
}

func TestGroupValidation(t *testing.T) {
	for _, change := range []func(*dto.Save){
		func(q *dto.Save) { q.Name = " " },
		func(q *dto.Save) { q.Name = strings.Repeat("ő", 21) },
		func(q *dto.Save) { q.Description = strings.Repeat("x", 4001) },
		func(q *dto.Save) { q.Category = "unknown" },
		func(q *dto.Save) { q.Visibility = "unknown" },
		func(q *dto.Save) { q.GroupType = new("unknown") },
		func(q *dto.Save) { q.Policy = nil },
		func(q *dto.Save) { q.Policy.RequiredFields = nil },
		func(q *dto.Save) { q.Policy.RequiredFields = []string{"private"} },
	} {
		q := validSave()
		change(&q)
		if _, code := Save(t.Context(), nil, bson.M{"userId": "me"}, q, nil); code != 400 {
			t.Fatal(q, code)
		}
	}
	q := validSave()
	q.Name = strings.Repeat("ő", 20)
	if !validGroup(q) {
		t.Fatal(q)
	}
	if _, code := Save(t.Context(), nil, nil, q, nil); code != 401 {
		t.Fatal(code)
	}
}

func TestNewGroupWithoutProductDefaultsToDating(t *testing.T) {
	_, user, _ := groupData()
	db := testdb.Offline(t, testdb.Failure())
	if _, code := Save(t.Context(), db.DB, user, validSave(), nil); code != 503 || db.Commands[0].Lookup("documents", "0", "groupType").StringValue() != "dating" {
		t.Fatal(code, db.Commands)
	}
}

func TestNewCommunityDefaultsToMemberMatching(t *testing.T) {
	_, user, _ := groupData()
	for _, choice := range []*bool{nil, new(true), new(false)} {
		q := validSave()
		q.GroupType = new("community")
		q.Policy.MemberMatching = choice
		db := testdb.Offline(t, testdb.Failure())
		_, code := Save(t.Context(), db.DB, user, q, nil)
		if code != 503 || db.Commands[0].Lookup("documents", "0", "policy", "memberMatching").Boolean() != (choice == nil || *choice) {
			t.Fatal(code, db.Commands)
		}
	}
}

func TestSaveNewGroup(t *testing.T) {
	_, user, _ := groupData()
	w, fail := testdb.Written(1), testdb.Failure()
	q := validSave()
	q.Policy.Workspace = true
	q.ImageURL = new("image")
	q.GroupType = new("work")
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{fail}, 503},
		{[]bson.D{w, testdb.DuplicateKey()}, 409},
		{[]bson.D{w, w, w, w, fail}, 503},
		{[]bson.D{w, w, w, w, memberRows(), userRows()}, 422},
	} {
		db := testdb.Offline(t, tc.steps...)
		_, code := Save(t.Context(), db.DB, user, q, func(_ context.Context, _ *mongo.Database, g bson.M) int {
			if g["name"] != "Group" || g["ownerUserId"] != "me" || g["imageUrl"] != "image" || g["groupType"] != "work" || text(g, "_id") == "" {
				t.Fatal(g)
			}
			return 422
		})
		if code != tc.want || len(db.Commands) != len(tc.steps) {
			t.Fatal(code, db.Commands)
		}
		policy := db.Commands[0].Lookup("documents", "0", "policy").Document()
		if !policy.Lookup("requiredFields", "1").IsZero() || policy.Lookup("policies", "0", "id").StringValue() != "policy" || !policy.Lookup("policies", "1").IsZero() {
			t.Fatal(policy)
		}
	}
}

func TestEditGroup(t *testing.T) {
	g, u, m := groupData()
	q := validSave()
	q.ID = "g"
	q.Version = new(int64(7))
	saved := bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: g}}
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{groupRows()}, 404},
		{[]bson.D{groupRows(bson.M{"lifecycleStatus": "under-review"}), memberRows(m)}, 403},
		{[]bson.D{groupRows(g), memberRows()}, 403},
		{[]bson.D{groupRows(g), memberRows(m), testdb.Failure()}, 503},
		{[]bson.D{groupRows(g), memberRows(m), bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: nil}}}, 409},
	} {
		db := testdb.Offline(t, tc.steps...)
		if _, code := Save(t.Context(), db.DB, u, q, nil); code != tc.want {
			t.Fatal(code, db.Commands)
		}
	}
	for _, kind := range []string{"work", "community", "dating"} {
		g["groupType"] = kind
		q.GroupType = new("dating") // Editing must not move an existing group to another product.
		if kind == "community" {
			g["policy"] = bson.M{"memberMatching": true}
			q.ImageURL = new("image")
		} else {
			q.ImageURL = nil
		}
		steps := append([]bson.D{groupRows(g), memberRows(m), saved, userRows(u)}, detailReplies()...)
		db := testdb.Offline(t, steps...)
		row, code := Save(t.Context(), db.DB, u, q, func(_ context.Context, _ *mongo.Database, group bson.M) int {
			if group["_id"] != "g" {
				t.Fatal(group)
			}
			return 200
		})
		if code != 200 || row["id"] != "g" {
			t.Fatal(code, db.Commands)
		}
		cmd := db.Commands[2]
		if cmd.Lookup("update", "$set", "policy", "memberMatching").Boolean() != (kind == "community") {
			t.Fatal(cmd)
		}
		if cmd.Lookup("query", "version").Int64() != 7 || cmd.Lookup("update", "$set", "groupType").StringValue() != kind || cmd.Lookup("update", "$unset").IsZero() != (q.ImageURL != nil) {
			t.Fatal(cmd)
		}
	}
}
