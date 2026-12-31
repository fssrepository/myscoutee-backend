package service

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	affinity "github.com/fssrepository/myscoutee-backend/go/domain/affinity/api"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/algorithm"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/algorithm/gen"
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	config "github.com/fssrepository/myscoutee-backend/go/domain/notifications/api"
	store "github.com/fssrepository/myscoutee-base/server/go/common/mongo"
	"github.com/fssrepository/myscoutee-base/server/go/common/util"
	accounts "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Weekly Game participation belongs to the profile in its own workspace.
// The room event is the output. There is no source event or organizer.
func (s EventScheduler) assignWeeklyRooms(ctx context.Context, box jobs.Outbox, run *jobs.JobRun, syncChat RoomChatSync) (int, int, error) {
	if run.Group != nil {
		return 0, 0, nil
	}
	size, ok := config.WeeklyRoomSize(run.Config.Parameters, true)
	if !ok {
		return 0, 0, fmt.Errorf("weekly min and max must be the same positive even number")
	}
	r := scheduledRoomRound(run)
	if r.start.IsZero() {
		// A manual run without configured slots still needs a stable weekly identity.
		day := run.Started.UTC()
		if day.IsZero() {
			day = time.Now().UTC()
		}
		r.start = day.Truncate(24*time.Hour).AddDate(0, 0, -(int(day.Weekday())+6)%7)
		r.suffix = ":" + run.Key + ":" + strconv.FormatInt(r.start.Unix(), 10)
	}
	// The global weekly job already partitions rooms by workspace. Include Work
	// and matching groups, excluding inactive groups and Voting communities.
	var excluded []string
	if err := box.DB.Collection("communityGroups").Distinct(ctx, "_id", bson.M{"$or": bson.A{
		bson.M{"groupType": "community", "policy.memberMatching": bson.M{"$ne": true}},
		bson.M{"lifecycleStatus": bson.M{"$in": bson.A{"deleted", "under-review"}}},
	}}).Decode(&excluded); err != nil {
		return 0, 0, err
	}
	scope := bson.M{"$nin": append(excluded, groups.BaseIDs[1])}
	filter := bson.M{"workspaceGroupId": scope, "profileStatus": "public", "operator": bson.M{"$ne": true}, "gameSettings.enabled": bson.M{"$ne": false}}
	if r.met {
		filter["gameSettings.met"] = true
	} else {
		filter["gameSettings.newContacts"] = bson.M{"$ne": false}
	}
	fields := bson.M{"userId": 1, "workspaceGroupId": 1, "status": 1, "profileStatus": 1, "gender": 1, "gameSettings": 1, "blockedUserIds": 1}
	profiles, err := store.Find[bson.M](ctx, box.DB.Collection("users"), filter, options.Find().SetProjection(fields))
	if err != nil || len(profiles) < size {
		return 0, 0, err
	}

	// A retry must not move people between existing chats or add back a leaver.
	prefix := "random-room:weekly" + r.suffix
	key := planMarkerKey("random", "random-room-members", prefix, "")
	completed, err := store.Find[bson.M](ctx, box.DB.Collection("schedulerPlanMarkers"), bson.M{"syncKey": bson.M{"$regex": "^" + regexp.QuoteMeta(key)}}, options.Find().SetProjection(bson.M{"userIds": 1, "ownerId": 1}))
	if err != nil {
		return 0, 0, err
	}
	assigned := map[string]bool{}
	occupied := map[string]bool{}
	for _, marker := range completed {
		occupied[memberText(marker, "ownerId")] = true
		for _, id := range accounts.ProfileStrings(marker["userIds"]) {
			assigned[id] = true
		}
	}
	rooms, people := len(completed), len(assigned)
	bySpace := map[string][]string{}
	var ids, spaces []string
	blocked := algorithm.Pairs{}
	kinds := map[string]string{}
	once := map[string]bool{}
	for _, u := range profiles {
		id, space := memberText(u, "userId"), memberText(u, "workspaceGroupId")
		if id == "" || assigned[id] || !r.participates(u) || accounts.ProfileStatus(memberText(u, "status"), memberText(u, "profileStatus")) != "public" {
			continue
		}
		if len(bySpace[space]) == 0 {
			spaces = append(spaces, space)
		}
		bySpace[space] = append(bySpace[space], id)
		ids = append(ids, id)
		kinds[id] = strings.ToLower(memberText(u, "gender"))
		addProfileBlocks(blocked, id, u)
		if settings, _ := u["gameSettings"].(bson.M); r.met && settings["excludeAfterSecondMeeting"] == true {
			once[id] = true
		}
	}
	if len(ids) < size {
		return rooms, people, nil
	}
	// These rooms end at the next slot. Record completed meetings before
	// either weekly rule can see the pair as new again, even after downtime.
	if _, err := s.projectEndedEvents(ctx, box.DB, scope, util.ISO(r.start), 0, bson.M{"$regex": "^random-room:weekly:"}); err != nil {
		return 0, 0, err
	}
	planner, err := s.weeklyPlanner(ctx, box.DB, r, ids, blocked, once)
	if err != nil {
		return 0, 0, err
	}
	slices.Sort(spaces)
	for _, space := range spaces {
		source := bson.M{"startAtIso": util.ISO(r.start), "endAtIso": util.ISO(r.start.AddDate(0, 0, 7))}
		if space != "" {
			source["workspaceGroupId"] = space
		}
		scopeID := prefix + ":"
		if space != "" {
			scopeID += space + ":"
		}
		for _, plan := range weeklyPlans(planner, bySpace[space], kinds, size, scopeID, occupied) {
			id := plan.Target.OwnerID
			a, code := s.publishRoom(ctx, box.DB, source, plan, false, syncChat)
			if code != 200 {
				return 0, 0, fmt.Errorf("weekly room creation failed (%d)", code)
			}
			notice := a.notification(nil, scopeID)
			if _, err := box.EnqueueOnce(ctx, id, notice); err != nil {
				return 0, 0, err
			}
			if err := recordPlanMarker(ctx, box.DB, "random", "random-room-members", id, scopeID, a.Members); err != nil {
				return 0, 0, err
			}
			rooms++
			people += len(a.Members)
		}
	}
	return rooms, people, nil
}

func (s EventScheduler) weeklyPlanner(ctx context.Context, db *mongo.Database, r roomRound, ids []string, blocked algorithm.Pairs, once map[string]bool) (algorithm.StableGroupPlanner, error) {
	var empty algorithm.StableGroupPlanner
	history, err := meetingHistory(ctx, db, ids)
	if err != nil {
		return empty, err
	}
	var met algorithm.Pairs
	if r.met {
		met = previousPairs(history, r.excludeRepeat, once)
	} else {
		// Disallow the pair even through a third player or a later swap.
		for _, pair := range history {
			blocked.Add(pair.LeftUserID, pair.RightUserID)
		}
		meetings, err := affinity.MeetingsBetween(ctx, db, ids)
		if err != nil {
			return empty, err
		}
		for _, pair := range meetings {
			blocked.Add(pair.Owner, pair.Related)
		}
	}
	graph, err := s.Graph(ctx, db, ids)
	if err != nil {
		return empty, err
	}
	planner := algorithm.NewPlanner(graph)
	planner.Restrict(blocked, met)
	return planner, nil
}

// Supply the standard planner with fixed-capacity targets for this workspace.
func weeklyPlans(planner algorithm.StableGroupPlanner, users []string, genders map[string]string, size int, scope string, occupied map[string]bool) []gen.GroupPlan {
	planner.Genders = genders
	targets := make([]gen.GroupTarget, len(users)/size)
	ordinal := 0
	for i := range targets {
		ordinal++
		for occupied[scope+strconv.Itoa(ordinal)] {
			ordinal++
		}
		id := scope + strconv.Itoa(ordinal)
		targets[i] = gen.GroupTarget{OwnerID: id, GroupID: id, Ordinal: ordinal, Range: algorithm.GroupRange{Min: size, Max: size}}
	}
	plans, _ := gen.GenerateTargets(planner, users, targets, genders, false)
	return plans
}
