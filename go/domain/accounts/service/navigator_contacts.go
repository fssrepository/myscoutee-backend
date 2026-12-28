package service

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/repository"
	store "github.com/fssrepository/myscoutee-base/server/go/common/mongo"
	"github.com/fssrepository/myscoutee-base/server/go/common/util"
	accounts "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"github.com/fssrepository/myscoutee-base/server/go/domain/chat/dto"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func normalizeContacts(rows []dto.NavigatorContact, now string) []dto.NavigatorContact {
	result := make([]dto.NavigatorContact, 0, len(rows))
	index := map[string]int{}
	for _, c := range rows {
		c.ID = strings.TrimSpace(c.ID)
		c.UserID = strings.TrimSpace(c.UserID)
		if now != "" {
			c.ID = cmp.Or(c.ID, c.UserID)
			if c.ID == "" {
				continue
			}
		}
		c.Name = util.FirstNonBlank(c.Name, "Contact")
		c.Initials = strings.TrimSpace(c.Initials)
		c.Gender = strings.TrimSpace(c.Gender)
		if c.Gender != "woman" {
			c.Gender = "man"
		}
		c.City = strings.TrimSpace(c.City)
		c.AvatarURL = strings.TrimSpace(c.AvatarURL)
		c.Headline = strings.TrimSpace(c.Headline)
		c.CreatedAtISO = util.FirstNonBlank(c.CreatedAtISO, now)
		c.UpdatedAtISO = util.FirstNonBlank(c.UpdatedAtISO, now)
		methods := make([]dto.NavigatorContactMethod, 0, len(c.Methods))
		for _, m := range c.Methods {
			m.Value = strings.TrimSpace(m.Value)
			if m.Value == "" {
				continue
			}
			m.ID = strings.TrimSpace(m.ID)
			if now != "" && m.ID == "" {
				m.ID = "method-" + util.UUID()
			}
			m.Type = strings.TrimSpace(m.Type)
			switch m.Type {
			case "phone", "sms", "whatsapp", "email", "facebook", "instagram", "telegram", "linkedin", "website":
			default:
				m.Type = "phone"
			}
			methods = append(methods, m)
		}
		c.Methods = methods
		if i, ok := index[c.ID]; ok && now != "" {
			result[i] = c
			continue
		}
		index[c.ID] = len(result)
		result = append(result, c)
	}
	return result
}

func NavigatorContacts(ctx context.Context, db *mongo.Database, id string) ([]dto.NavigatorContact, error) {
	if id == "" {
		return []dto.NavigatorContact{}, nil
	}
	rows, err := repository.Contacts(ctx, db, id)
	if err != nil || len(rows) == 0 {
		return []dto.NavigatorContact{}, err
	}
	hidden, err := hiddenContacts(ctx, db, id)
	if err != nil {
		return nil, err
	}
	return normalizeContacts(slices.DeleteFunc(rows, hidden.contains), ""), nil
}

type contactExclusions map[string]bool

func (hidden contactExclusions) contains(c dto.NavigatorContact) bool {
	return hidden[cmp.Or(c.UserID, c.ID)]
}

// Use the user ID and reverse block indexes in one read for the whole address book.
func hiddenContacts(ctx context.Context, db *mongo.Database, id string) (contactExclusions, error) {
	rows, err := store.Find[bson.M](ctx, db.Collection("users"), bson.M{"$or": bson.A{
		bson.M{"userId": id}, bson.M{"blockedUserIds": id},
	}}, options.Find().SetProjection(bson.M{"userId": 1, "blockedUserIds": 1}))
	if err != nil {
		return nil, err
	}
	hidden := map[string]bool{}
	for _, row := range rows {
		if userID := text(row, "userId"); userID != id {
			hidden[userID] = true
		} else {
			for _, peer := range accounts.ProfileStrings(row["blockedUserIds"]) {
				hidden[peer] = true
			}
		}
	}
	return hidden, nil
}

func SaveContacts(ctx context.Context, db *mongo.Database, id string, items []dto.NavigatorContact, remove string) ([]dto.NavigatorContact, error) {
	if id == "" || remove != "" && strings.TrimSpace(remove) == "" {
		return []dto.NavigatorContact{}, nil
	}
	hidden, err := hiddenContacts(ctx, db, id)
	if err != nil {
		return nil, err
	}
	now := util.ISO(time.Now())
	next := slices.DeleteFunc(normalizeContacts(items, now), hidden.contains)
	if remove == "" && len(hidden) > 0 {
		// PUT replaces the visible address book. Keep entries that the editor never received.
		previous, err := repository.Contacts(ctx, db, id)
		if err != nil {
			return nil, err
		}
		for _, c := range previous {
			if hidden.contains(c) {
				next = append(next, c)
			}
		}
	}
	rows, err := repository.UpdateContacts(ctx, db, id, next, strings.TrimSpace(remove), now)
	if err != nil {
		return nil, err
	}
	visible := slices.DeleteFunc(rows, hidden.contains)
	return normalizeContacts(visible, ""), repository.SetContactCount(ctx, db, id, len(visible))
}

func RefreshContactCounts(ctx context.Context, db *mongo.Database, actor, peer string) error {
	followers, err := store.Find[bson.M](ctx, db.Collection("users"), bson.M{"$or": bson.A{
		bson.M{"userId": actor, "following.organizerIds": peer}, bson.M{"userId": peer, "following.organizerIds": actor},
	}}, options.Find().SetProjection(bson.M{"userId": 1}))
	if err != nil {
		return err
	}
	for _, user := range followers {
		if err := RefreshForViewers(ctx, db, []string{text(user, "userId")}); err != nil {
			return err
		}
	}
	for _, id := range []string{actor, peer} {
		ids, err := repository.SavedCandidateIDs(ctx, db, id)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			continue
		}
		hidden, err := hiddenContacts(ctx, db, id)
		if err != nil {
			return err
		}
		count := 0
		for _, saved := range ids {
			if !hidden[saved] {
				count++
			}
		}
		if err := repository.SetContactCount(ctx, db, id, count); err != nil {
			return err
		}
	}
	return nil
}

func contactProfileFilter(viewer bson.M, target string) bson.M {
	return bson.M{"userId": target, "workspaceGroupId": bson.M{"$in": bson.A{nil, viewer["workspaceGroupId"]}}}
}

func ContactProfile(ctx context.Context, db *mongo.Database, viewer bson.M, target string) (bson.M, error) {
	result := bson.M{"user": nil, "experiences": bson.A{}, "hiddenFields": []string{}}
	target = strings.TrimSpace(target)
	if target == "" {
		return result, nil
	}
	record, err := store.One[bson.M](db.Collection("users").FindOne(ctx, contactProfileFilter(viewer, target)))
	if err != nil || record == nil {
		return result, err
	}
	user := *record
	if accounts.PersonalBlockBetween(viewer, user) {
		return result, nil
	}
	actor := text(viewer, "userId")
	owner, friend := target == actor, false
	if !owner && actor != "" {
		friend, err = (accounts.FriendshipFacts{DB: db}).PairExists(ctx, target, actor)
		if err != nil {
			return nil, err
		}
	}
	// Filter this response only. Never persist the viewer-specific profile.
	hidden := map[string]bool{}
	fields := []string{}
	for _, raw := range list(user["profileDetails"]) {
		g := doc(raw)
		if g == nil {
			continue
		}
		rows := bson.A{}
		for _, r := range list(g["rows"]) {
			row := doc(r)
			if row == nil {
				continue
			}
			k := text(row, "labelKey")
			selectable := strings.HasPrefix(k, "profile.details.") || k == "profile.profession" || k == "profile.experience.workplace" || k == "profile.experience.school"
			if !selectable || owner || row["privacy"] == "Public" || friend && row["privacy"] == "Friends" {
				rows = append(rows, row)
			} else if !hidden[k] {
				fields = append(fields, k)
				hidden[k] = true
			}
		}
		g["rows"] = rows
	}
	value := GameCard(user)
	value["interfaceMode"] = user["interfaceMode"]
	value["notificationPreferences"] = bson.M{"muted": doc(user["notificationPreferences"])["muted"] == true}
	value["impressions"], err = impressions(ctx, db, user)
	if err != nil {
		return nil, err
	}
	entries, err := Experiences(ctx, db, target)
	if err != nil {
		return nil, err
	}
	result["user"], result["hiddenFields"] = value, fields
	result["experiences"] = slices.DeleteFunc(entries, func(v any) bool {
		kind := text(doc(v), "type")
		return kind == "Workspace" && hidden["profile.experience.workplace"] || kind == "School" && hidden["profile.experience.school"]
	})
	return result, nil
}
