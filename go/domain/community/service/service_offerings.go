package service

import (
	"cmp"
	"context"
	profile "github.com/fssrepository/myscoutee-backend/go/domain/accounts/api"
	"github.com/fssrepository/myscoutee-backend/go/domain/community/dto"
	reviews "github.com/fssrepository/myscoutee-backend/go/domain/feedback/api"
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	store "github.com/fssrepository/myscoutee-base/server/go/common/mongo"
	accounts "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"math"
	"slices"
	"strconv"
	"strings"
)

func VisibleOfferingMetadata(ctx context.Context, db *mongo.Database, actor string, ids []string) (map[string]bson.M, error) {
	out := map[string]bson.M{}
	if len(ids) == 0 {
		return out, nil
	}
	keys := make([]store.MongoID, len(ids))
	for i, id := range ids {
		keys[i] = store.MongoID(id)
	}
	filter := bson.M{"_id": bson.M{"$in": keys}, "baseGroupId": groups.BaseIDs[1], "$or": bson.A{bson.M{"status": "published"}, bson.M{"ownerAccountId": actor}, bson.M{"staffAccountIds": actor}}}
	rows, err := store.Find[bson.M](ctx, db.Collection("serviceOfferings"), filter, options.Find().SetProjection(bson.M{"title": 1, "imageUrls": 1}))
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[documentID(row)] = row
	}
	return out, nil
}

const offerings = "serviceOfferings"

type OfferingQuery struct {
	Scope, Status, Category, Search, Cursor, Sort string
	MaxDistanceKm                                 *float64
	ServiceIDs                                    []string
	Size                                          int
}

func validDistance(d *float64) bool { return d == nil || *d >= 1 && *d <= 20000 }
func inactive(p bson.M) bool {
	return p == nil || slices.Contains([]string{"inactive", "blocked", "deleted"}, text(p, "profileStatus"))
}
func discoveryProfiles(ctx context.Context, db *mongo.Database, ids []string) (map[string]bson.M, error) {
	fields := bson.M{"userId": 1, "accountUserId": 1, "name": 1, "images": bson.M{"$slice": 1}, "profileStatus": 1, "blockedUserIds": 1, "locationCoordinates": 1, "languages": 1}
	rows, err := store.Find[bson.M](ctx, db.Collection("users"), bson.M{"workspaceGroupId": groups.BaseIDs[1], "accountUserId": bson.M{"$in": ids}}, options.Find().SetProjection(fields))
	profiles := map[string]bson.M{}
	for _, p := range rows {
		profiles[text(p, "accountUserId")] = p
	}
	return profiles, err
}
func offeringItem(service dto.ServiceOffering, actor string, owner bson.M, distance any, summary reviews.Summary) bson.M {
	var avatar any
	if images, ok := owner["images"].(bson.A); ok && len(images) > 0 {
		avatar = images[0]
	}
	return bson.M{"service": service, "ownerUserId": owner["userId"], "ownerName": owner["name"], "ownerAvatarUrl": avatar, "feedback": summary, "distanceKm": distance, "canManage": actor == service.OwnerAccountID}
}
func visibleOffering(ctx context.Context, db *mongo.Database, actor, id string) (*dto.ServiceOffering, int) {
	row, err := store.One[dto.ServiceOffering](db.Collection(offerings).FindOne(ctx, bson.M{"_id": store.MongoID(id), "baseGroupId": groups.BaseIDs[1], "$or": bson.A{bson.M{"status": "published"}, bson.M{"ownerAccountId": actor}}}))
	if err != nil {
		return nil, 503
	}
	if row == nil {
		return nil, 404
	}
	return row, 200
}
func offeringAccess(ctx context.Context, db *mongo.Database, actor, id string) (*dto.ServiceOffering, bson.M, bson.M, int) {
	row, status := visibleOffering(ctx, db, actor, id)
	if status != 200 {
		return nil, nil, nil, status
	}
	profiles, err := discoveryProfiles(ctx, db, []string{actor, row.OwnerAccountID})
	if err != nil {
		return nil, nil, nil, 503
	}
	viewer, owner := profiles[actor], profiles[row.OwnerAccountID]
	if viewer == nil || owner == nil || actor != row.OwnerAccountID && (inactive(owner) || accounts.PersonalBlockBetween(viewer, owner)) {
		return nil, nil, nil, 404
	}
	return row, viewer, owner, 200
}
func OfferingDetail(ctx context.Context, db *mongo.Database, actor, id string) (bson.M, int) {
	row, viewer, owner, status := offeringAccess(ctx, db, actor, id)
	if status != 200 {
		return nil, status
	}
	stats, err := reviews.ServiceSummaries(ctx, db, viewer, []string{id})
	if err != nil {
		return nil, 503
	}
	return offeringItem(*row, actor, owner, profile.Distance(owner, viewer), stats[id]), 200
}

// Never expose case references, reviewer identities or private comments in the picker.
func OfferingReviews(ctx context.Context, db *mongo.Database, actor, id string, q OfferingQuery) (bson.M, int) {
	page, size, valid := casePage(q.Cursor, q.Size)
	if !valid {
		return nil, 400
	}
	_, viewer, _, status := offeringAccess(ctx, db, actor, id)
	if status != 200 {
		return nil, status
	}
	match, err := reviews.ServiceFilter(ctx, db, viewer, []string{id})
	if err != nil {
		return nil, 503
	}
	opts := options.Find().SetSort(bson.D{{Key: "submittedAtIso", Value: -1}, {Key: "_id", Value: 1}}).SetSkip(int64(page * size)).SetLimit(int64(size + 1)).
		SetProjection(bson.M{"_id": 0, "average": 1, "criteria": 1, "submittedAtIso": 1, "providerAccountId": 1})
	rows, err := store.Find[bson.M](ctx, db.Collection(reviews.Evaluations), match, opts)
	if err != nil {
		return nil, 503
	}
	var next any
	if len(rows) > size {
		rows = rows[:size]
		next = strconv.Itoa(page + 1)
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = text(r, "providerAccountId")
	}
	items := make([]bson.M, 0, len(rows))
	if len(ids) > 0 {
		profiles, err := discoveryProfiles(ctx, db, ids)
		if err != nil {
			return nil, 503
		}
		for i, r := range rows {
			items = append(items, bson.M{"providerName": text(profiles[ids[i]], "name"), "submittedAtIso": r["submittedAtIso"], "average": r["average"], "criteria": r["criteria"]})
		}
	}
	return bson.M{"items": items, "nextCursor": next}, 200
}

type offeringMatch struct {
	id, updated, owner string
	distance           any
}

func distanceOrder(d any) float64 {
	if n, ok := d.(float64); ok {
		return n
	}
	return math.Inf(1)
}
func OfferingsPage(ctx context.Context, db *mongo.Database, actor string, q OfferingQuery) (bson.M, int) {
	page, size, valid := casePage(q.Cursor, q.Size)
	if !valid || !slices.Contains([]string{"", "distance", "recent", "relevant"}, q.Sort) || len(q.ServiceIDs) > 100 || !slices.Contains([]string{"own", "all", "discover"}, q.Scope) || !slices.Contains([]string{"draft", "published", "trash"}, q.Status) || !validDistance(q.MaxDistanceKm) {
		return nil, 400
	}
	filter := bson.M{"baseGroupId": groups.BaseIDs[1], "status": "published"}
	if q.Scope == "own" {
		filter["status"], filter["ownerAccountId"] = q.Status, actor
	}
	if q.Scope == "discover" {
		filter["ownerAccountId"] = bson.M{"$ne": actor}
	}
	if strings.TrimSpace(q.Category) != "" {
		filter["category"] = q.Category
	}
	if q.ServiceIDs != nil {
		keys := make([]store.MongoID, len(q.ServiceIDs))
		for i, id := range q.ServiceIDs {
			keys[i] = store.MongoID(id)
		}
		filter["_id"] = bson.M{"$in": keys}
	}
	// Avoid materializing pricing and slot definitions before the distance sort.
	projection := bson.M{"ownerAccountId": 1, "updatedAtIso": 1}
	if q.Scope == "discover" {
		projection["maxDistanceKm"], projection["languages"] = 1, 1
	}
	needle := strings.ToLower(strings.TrimSpace(q.Search))
	if needle != "" {
		projection["title"], projection["description"] = 1, 1
	}
	candidates, err := store.Find[dto.ServiceOffering](ctx, db.Collection(offerings), filter, options.Find().SetProjection(projection))
	if err != nil {
		return nil, 503
	}
	ids := []string{actor}
	seen := map[string]bool{actor: true}
	candidates = slices.DeleteFunc(candidates, func(v dto.ServiceOffering) bool {
		if v.ID == nil || needle != "" && (v.Title == nil || v.Description == nil || !strings.Contains(strings.ToLower(*v.Title+"\n"+*v.Description), needle)) {
			return true
		}
		if !seen[v.OwnerAccountID] {
			seen[v.OwnerAccountID] = true
			ids = append(ids, v.OwnerAccountID)
		}
		return false
	})
	profiles, err := discoveryProfiles(ctx, db, ids)
	if err != nil {
		return nil, 503
	}
	viewer := profiles[actor]
	if viewer == nil {
		return nil, 404
	}
	languages := accounts.ProfileStrings(viewer["languages"])
	matches := []offeringMatch{}
	for _, v := range candidates {
		owner := profiles[v.OwnerAccountID]
		if inactive(owner) || accounts.PersonalBlockBetween(viewer, owner) {
			continue
		}
		d := profile.Distance(owner, viewer)
		if q.MaxDistanceKm != nil && distanceOrder(d) > *q.MaxDistanceKm {
			continue
		}
		if q.Scope == "discover" {
			if v.MaxDistanceKm != nil && distanceOrder(d) > *v.MaxDistanceKm {
				continue
			}
			if len(v.Languages) > 0 && !slices.ContainsFunc(v.Languages, func(l string) bool { return slices.Contains(languages, l) }) {
				continue
			}
		}
		matches = append(matches, offeringMatch{*v.ID, v.UpdatedAtISO, v.OwnerAccountID, d})
	}
	sortFeedback := q.Scope != "own" && (q.Sort == "recent" || q.Sort == "relevant")
	var stats map[string]reviews.Summary
	summaries := func(rows []offeringMatch) (map[string]reviews.Summary, error) {
		keys := make([]string, len(rows))
		for i, r := range rows {
			keys[i] = r.id
		}
		return reviews.ServiceSummaries(ctx, db, viewer, keys)
	}
	if sortFeedback {
		stats, err = summaries(matches)
		if err != nil {
			return nil, 503
		}
	}
	slices.SortFunc(matches, func(a, b offeringMatch) int {
		if q.Scope == "own" {
			return cmp.Or(cmp.Compare(b.updated, a.updated), cmp.Compare(a.id, b.id))
		}
		switch q.Sort {
		case "relevant":
			return cmp.Or(cmp.Compare(stats[b.id].Average, stats[a.id].Average), cmp.Compare(a.id, b.id))
		case "recent":
			return cmp.Or(cmp.Compare(stats[b.id].Latest, stats[a.id].Latest), cmp.Compare(a.id, b.id))
		}
		return cmp.Or(cmp.Compare(distanceOrder(a.distance), distanceOrder(b.distance)), cmp.Compare(a.id, b.id))
	})
	start := min(page*size, len(matches))
	end := min(start+size, len(matches))
	window := matches[start:end]
	items := []bson.M{}
	if len(window) > 0 {
		keys := make([]store.MongoID, 0, len(window))
		for _, m := range window {
			keys = append(keys, store.MongoID(m.id))
		}
		filter["_id"] = bson.M{"$in": keys}
		rows, err := store.Find[dto.ServiceOffering](ctx, db.Collection(offerings), filter)
		if err != nil {
			return nil, 503
		}
		index := map[string]dto.ServiceOffering{}
		for _, row := range rows {
			if row.ID != nil {
				index[*row.ID] = row
			}
		}
		if !sortFeedback {
			stats, err = summaries(window)
			if err != nil {
				return nil, 503
			}
		}
		for _, m := range window {
			if v, ok := index[m.id]; ok && v.OwnerAccountID == m.owner {
				owner := profiles[m.owner]
				items = append(items, offeringItem(v, actor, owner, m.distance, stats[m.id]))
			}
		}
	}
	var next any
	if end < len(matches) {
		next = strconv.Itoa(page + 1)
	}
	return bson.M{"items": items, "total": len(matches), "nextCursor": next}, 200
}
