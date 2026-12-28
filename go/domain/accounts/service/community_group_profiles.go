package service

import (
	"context"
	"maps"
	"net/http"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/config"
	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/repository"
	"github.com/fssrepository/myscoutee-backend/go/domain/groups/mapper"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
)

func Select(ctx context.Context, a base.Accounts, p *base.Principal, r *http.Request) int {
	path := r.URL.Path
	if config.AccountPath(path) {
		return 0
	}
	account := p.User
	uid := text(account, "userId")
	id := text(account, "activeWorkspaceGroupId")
	enabled := groups.EnabledTypes(a.DB)
	profileRead := path == "/auth/me/profile-ext" && r.Method == "GET"
	explicit := profileRead && r.URL.Query().Has("groupId")
	if explicit {
		id = strings.TrimSpace(r.URL.Query().Get("groupId"))
	}
	if id == "" && (enabled.Allows("dating") || p.Operator || path == "/auth/me") {
		return 0
	}
	var group, member, selected bson.M
	status := 403
	if id != "" {
		group, member, selected, status = repository.Workspace(ctx, a.DB, uid, id)
	}
	// Only restore an unavailable saved selection on bootstrap. Never redirect a
	// write or an explicit selection to a different profile.
	if profileRead && !explicit && (status == 404 || id == "") {
		for _, kind := range enabled {
			next := groups.BaseID(kind)
			if next == "" {
				if repository.Activate(ctx, a.DB, uid, nil) != nil {
					return 503
				}
				return 0
			}
			group, member, selected, status = repository.Workspace(ctx, a.DB, uid, next)
			if status == 503 {
				return status
			}
			if status == 0 {
				if repository.Activate(ctx, a.DB, uid, next) != nil {
					return 503
				}
				break
			}
		}
	}
	if status != 0 {
		return status
	}
	p.User = selected
	if path == "/auth/me/profile-ext" {
		p.Workspace = mapper.Workspace(group, member, p.User)
	}
	return 0
}

func asUser(result bson.M) bson.M {
	user := maps.Clone(result)
	for _, key := range []string{"counterOverrides", "filterCount", "filterPreferences", "gameSettings"} {
		delete(user, key)
	}
	return user
}

func extended(ctx context.Context, a base.Accounts, p *base.Principal, r *http.Request, result, account bson.M) error {
	entries, err := Experiences(ctx, a.DB, text(p.User, "userId"))
	if err != nil {
		return err
	}
	var parent bson.M
	if p.Workspace != nil {
		q := *p
		q.User = account
		q.Admin = false
		q.Operator = account["operator"] == true
		value := q.Profile("")
		if err = load(ctx, a, &q, value); err != nil {
			return err
		}
		parent = asUser(value)
	}
	out := bson.M{"profileExt": bson.M{"profile": asUser(result), "experienceEntries": entries, "affiliateCode": nil}, "workspace": p.Workspace, "accountProfile": parent}
	for _, key := range []string{"counterOverrides", "filterCount", "filterPreferences", "gameSettings"} {
		out[key] = result[key]
	}
	if r.URL.Query().Has("groupId") {
		var id any
		if g := r.URL.Query().Get("groupId"); strings.TrimSpace(g) != "" {
			id = g
		}
		err = repository.Activate(ctx, a.DB, text(account, "userId"), id)
		if err != nil {
			return err
		}
	}
	clear(result)
	maps.Copy(result, out)
	return nil
}
