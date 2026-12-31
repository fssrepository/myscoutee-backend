package api

import (
	"context"
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	accounts "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

const Evaluations = "feedbackEvaluations"

var Criteria = []string{"quality", "reliability", "communication", "value"}

type Summary struct {
	Average  float64            `json:"average" bson:"average"`
	Count    int                `json:"count" bson:"count"`
	Latest   string             `json:"latestAtIso" bson:"latestAtIso"`
	Criteria map[string]float64 `json:"criteria" bson:"criteria"`
}

func SummaryFields(key any) bson.M {
	fields := bson.M{"_id": key, "count": bson.M{"$sum": 1}, "average": bson.M{"$avg": "$average"}}
	for _, k := range Criteria {
		fields[k] = bson.M{"$avg": "$criteria." + k}
	}
	return fields
}

// Both lists and details use the Community profile's blocks in both directions.
func ServiceFilter(ctx context.Context, db *mongo.Database, viewer bson.M, ids []string) (bson.M, error) {
	var hidden []string
	blocks := bson.A{bson.M{"blockedUserIds": viewer["userId"]}}
	if outgoing := accounts.ProfileStrings(viewer["blockedUserIds"]); len(outgoing) > 0 {
		blocks = append(blocks, bson.M{"userId": bson.M{"$in": outgoing}})
	}
	err := db.Collection("users").Distinct(ctx, "accountUserId", bson.M{"workspaceGroupId": groups.BaseIDs[1], "$or": blocks}).Decode(&hidden)
	match := bson.M{"baseGroupId": groups.BaseIDs[1], "serviceId": bson.M{"$in": ids}, "status": "feedbacked"}
	if len(hidden) > 0 {
		match["viewerAccountId"] = bson.M{"$nin": hidden}
		match["providerAccountId"] = bson.M{"$nin": hidden}
	}
	return match, err
}

func ServiceSummaries(ctx context.Context, db *mongo.Database, viewer bson.M, ids []string) (map[string]Summary, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	match, err := ServiceFilter(ctx, db, viewer, ids)
	if err != nil {
		return nil, err
	}
	fields := SummaryFields("$serviceId")
	fields["latestAtIso"] = bson.M{"$max": "$submittedAtIso"}
	values := bson.M{}
	for _, k := range Criteria {
		values[k] = "$" + k
	}
	cur, err := db.Collection(Evaluations).Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: match}}, {{Key: "$group", Value: fields}},
		{{Key: "$project", Value: bson.M{"average": 1, "count": 1, "latestAtIso": 1, "criteria": values}}},
	})
	if err != nil {
		return nil, err
	}
	var rows []struct {
		ID      string `bson:"_id"`
		Summary `bson:",inline"`
	}
	err = cur.All(ctx, &rows)
	out := make(map[string]Summary, len(rows))
	for _, r := range rows {
		out[r.ID] = r.Summary
	}
	return out, err
}
