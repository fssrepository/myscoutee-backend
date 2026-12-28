package service

import (
	"context"
	"maps"
	"net/http"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/repository"
	affinity "github.com/fssrepository/myscoutee-backend/go/domain/affinity/service"
	notifications "github.com/fssrepository/myscoutee-backend/go/domain/notifications/service"
	platform "github.com/fssrepository/myscoutee-backend/go/domain/platform/service"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
)

type ProfileWriter struct{}

func (ProfileWriter) JobGroup(ctx context.Context, db *mongo.Database, u bson.M) (*string, error) {
	return platform.JobGroup(ctx, db, u)
}

func profileAge(birthday string, today time.Time) (int, bool) {
	birth, err := time.Parse(time.DateOnly, birthday)
	if err != nil || birth.Year() == 0 {
		return 0, false
	}
	age := today.Year() - birth.Year()
	if today.Month() < birth.Month() || today.Month() == birth.Month() && today.Day() < birth.Day() {
		age--
	}
	return age, age >= 18
}

func (ProfileWriter) Enrich(ctx context.Context, accounts base.Accounts, p *base.Principal, input, fields bson.M) int {
	birthday, _ := input["birthday"].(string)
	// Compact admin and operator profiles have no birthday field. Never take
	// the role or age from the submitted form.
	compact := p.Admin || p.Operator || accounts.Demo && strings.HasPrefix(p.UserID, "admin-demo-")
	if !compact || input["birthday"] != nil && input["birthday"] != "" {
		age, valid := profileAge(birthday, time.Now())
		if !valid {
			return http.StatusBadRequest
		}
		fields["birthday"], fields["age"] = birthday, age
	}
	for _, key := range strings.Fields("height physique horoscope statusText hostTier traitLabel headline about") {
		v, _ := input[key].(string)
		fields[key] = v
	}
	for _, key := range []string{"completion", "profileFormVersion"} {
		fields[key] = base.Count(input[key])
	}
	if p.User["profileStatus"] == "onboarding" && p.User["interfaceMode"] == nil {
		fields["interfaceMode"] = "lite"
	}
	if p.User["gameSettings"] == nil {
		fields["gameSettings"] = gameSettings(nil)
	}
	fields["languages"] = base.ProfileStrings(input["languages"])
	fields["profileDetails"] = details(input)
	fields["impressions"] = storedImpressions(doc(input["impressions"]))
	updated := maps.Clone(p.User)
	maps.Copy(updated, fields)
	score, err := affinity.AbsoluteUser(ctx, accounts.DB, updated)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	fields["affinity"] = score
	return 0
}

func (ProfileWriter) Saved(ctx context.Context, a base.Accounts, p *base.Principal, body, result bson.M, extended, completingRegistration bool) error {
	if completingRegistration && (p.User["profileStatus"] == "public" || p.User["profileStatus"] == "friends only") {
		if err := repository.InitializePreferences(ctx, a.DB, p.UserID, defaultPreferences(p.User)); err != nil {
			return err
		}
	}
	if completingRegistration && p.User["profileStatus"] != "onboarding" && p.User["status"] == "A" {
		if err := notifications.MemberJoined(ctx, a.Roles(), p.User); err != nil {
			return err
		}
	}
	if err := affinity.UserChanged(ctx, a.DB, p.User); err != nil {
		return err
	}
	if err := load(ctx, a, p, result); err != nil {
		return err
	}
	for _, key := range []string{"counterOverrides", "filterCount", "filterPreferences"} {
		delete(result, key)
	}
	if extended {
		_, err := SaveExperiences(ctx, a.DB, p.User, list(body["experienceEntries"]))
		return err
	}
	return nil
}

func storedImpressions(input bson.M) bson.M {
	if input == nil {
		return nil
	}
	result := bson.M{}
	for _, role := range []string{"host", "member"} {
		s := doc(input[role])
		if s == nil {
			continue
		}
		out := bson.M{}
		for _, key := range strings.Fields("unreadCount peopleMet totalEvents repeatCount noShowCount") {
			if n, ok := s[key].(float64); ok {
				out[key] = int32(n)
			}
		}
		if n, ok := s["averageRating"].(float64); ok {
			out["averageRating"] = n
		}
		for _, key := range strings.Fields("vibeBadges personalityBadges categoryBadges") {
			out[key] = base.ProfileStrings(s[key])
		}
		traits := bson.A{}
		for _, v := range list(s["personalityTraits"]) {
			row := doc(v)
			id, label := text(row, "id"), text(row, "label")
			if idx := resolveTrait(id, label); idx >= 0 {
				id = definitions[idx].id
				label = definitions[idx].label
			}
			if id != "" && label != "" {
				traits = append(traits, bson.M{"id": id, "label": label, "percent": base.Count(row["percent"]), "evidenceCount": base.Count(row["evidenceCount"]), "lastRatedAtIso": text(row, "lastRatedAtIso")})
			}
		}
		out["personalityTraits"] = traits
		result[role] = out
	}
	return result
}
