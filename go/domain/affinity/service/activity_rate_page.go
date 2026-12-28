package service

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/affinity/dto"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

type rateProjection struct {
	item      *dto.RateMenuItem
	at, day   int64
	meters    int32
	relevance float64
}

func rateOrder(q dto.RateQuery) (string, string, bool) {
	sort := strings.ToLower(rateText(q.Sort))
	inner := ""
	for _, v := range []*string{q.SecondaryFilter, q.SortDirection} {
		key := strings.ToLower(rateText(v))
		if key == "recent" || key == "relevant" || key == "past" {
			inner = key
			break
		}
	}
	if inner == "" {
		switch {
		case sort == "relevance":
			inner = "relevant"
		case sort != "distance" && strings.EqualFold(rateText(q.SortDirection), "asc"):
			inner = "past"
		default:
			inner = "recent"
		}
	}
	ascending := inner == "past"
	if sort == "relevance" {
		inner = "relevant"
	}
	return sort, inner, ascending
}

func rateRelevance(v dto.RateMenuItem) float64 {
	g, r := rateScore(v.ScoreGiven), rateScore(v.ScoreReceived)
	if v.Direction == "mutual" {
		if g > 0 && r > 0 {
			return 2 * g * r / (g + r)
		}
		return 0
	}
	if g > 0 {
		return g
	}
	return 5
}
func socialRate(v *dto.RateMenuItem) bool {
	context := rateText(v.SocialContext)
	return v.Mode == "individual" && context == "friends-in-common" || v.Mode == "pair" && context == "separated-friends"
}

type rateBucket struct {
	mode, direction string
	social          bool
}

func selectedRates(q dto.RateQuery) rateBucket {
	mode := strings.ToLower(strings.TrimSpace(q.Mode))
	switch mode {
	case "single":
		mode = "individual"
	case "pair":
	default:
		mode = ""
	}
	return rateBucket{mode, strings.ToLower(strings.TrimSpace(q.Direction)), q.SocialBadgeEnabled != nil && *q.SocialBadgeEnabled}
}

func (b rateBucket) matches(v *dto.RateMenuItem) bool {
	return b.mode == v.Mode && b.direction == v.Direction && b.social == socialRate(v)
}

func ratePage(q dto.RateQuery, items []dto.RateMenuItem, result *dto.ActivityRatePageResponse) {
	bucket := selectedRates(q)
	start, end := rateMillis(rateText(q.RangeStartISO), 0, false), rateMillis(rateText(q.RangeEndISO), math.MaxInt64, true)
	rows := make([]rateProjection, 0, len(items))
	if rateText(q.Cursor) == "" {
		result.RateCounters = &dto.RateCounters{Regular: make(map[string]int), Social: make(map[string]int)}
	}
	for i := range items {
		v := &items[i]
		if counters := result.RateCounters; counters != nil {
			counts := counters.Regular
			if socialRate(v) {
				counts = counters.Social
			}
			counts[v.Mode+"-"+v.Direction]++
		}
		if !bucket.matches(v) {
			continue
		}
		at := rateMillis(v.HappenedAt, 0, false)
		if at < start || at > end {
			continue
		}
		meters := int32(0)
		if v.DistanceMetersExact != nil {
			meters = *v.DistanceMetersExact
		}
		rows = append(rows, rateProjection{v, at, time.UnixMilli(at).UTC().Truncate(24 * time.Hour).UnixMilli(), meters, rateRelevance(*v)})
	}
	sort, inner, asc := rateOrder(q)
	slices.SortFunc(rows, func(a, b rateProjection) int {
		group, exact := cmp.Compare(b.day, a.day), 0
		if asc {
			group = -group
		}
		if sort == "distance" {
			group = cmp.Compare(a.meters/5000, b.meters/5000)
			exact = cmp.Compare(a.meters, b.meters)
		}
		order, score := cmp.Compare(b.at, a.at), cmp.Compare(b.relevance, a.relevance)
		switch inner {
		case "past":
			order = -order
		case "relevant":
			order, score = score, order
		}
		return cmp.Or(group, order, score, exact, strings.Compare(a.item.ID, b.item.ID))
	})
	var cursor struct {
		ID string `json:"id"`
	}
	offset := 0
	if json.Unmarshal([]byte(rateText(q.Cursor)), &cursor) == nil {
		for i, v := range rows {
			if strings.TrimSpace(cursor.ID) == v.item.ID {
				offset = i + 1
				break
			}
		}
	}
	limit := 50
	if q.Limit != nil {
		limit = int(min(200, max(1, *q.Limit)))
	}
	result.Total = len(rows)
	stop := min(len(rows), offset+limit)
	result.Items = make([]dto.RateMenuItem, 0, stop-offset)
	for _, v := range rows[offset:stop] {
		result.Items = append(result.Items, *v.item)
	}
	if stop < len(rows) {
		cursor.ID = rows[stop-1].item.ID
		raw, _ := json.Marshal(cursor)
		next := string(raw)
		result.NextCursor = &next
	}
}

func QueryRatePage(ctx context.Context, db *mongo.Database, viewer bson.M, q dto.RateQuery, present func(bson.M) bson.M) (dto.ActivityRatePageResponse, error) {
	result := dto.ActivityRatePageResponse{GameCounter: int32(account.Count(object(viewer["activities"])["game"])), Items: []dto.RateMenuItem{}, Users: []bson.M{}}
	// Only the first page returns counters for the other buckets.
	var selected *rateBucket
	if rateText(q.Cursor) != "" {
		bucket := selectedRates(q)
		selected = &bucket
	}
	items, err := rateItems(ctx, db, viewer, rateText(q.CampaignID), selected)
	if err != nil {
		return result, err
	}
	ratePage(q, items, &result)
	ids := rateDisplayIDs(result.Items)
	users, err := loadRateUsers(ctx, db, ids, false)
	if err != nil {
		return result, err
	}
	for _, id := range ids {
		if u := users[id]; u != nil {
			result.Users = append(result.Users, present(u))
		}
	}
	return result, nil
}
