package controller

import (
	"encoding/json"
	"net/http"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/api"
	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/repository"
	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/service"
	affinity "github.com/fssrepository/myscoutee-backend/go/domain/affinity/service"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
)

func Register(mux *http.ServeMux, authn *auth.Auth) {
	registerContacts(mux, authn)
	mux.HandleFunc("POST /game-cards/query", authn.Require(queryCards))
	mux.HandleFunc("POST /activities/events/following", authn.Require(following))
	mux.HandleFunc("GET /activities/events/following/members", authn.Require(following))
	mux.HandleFunc("POST /auth/me/realtime/long-poll", authn.Require(realtime))
	mux.HandleFunc("GET /auth/me/experiences", authn.Require(experiences))
	mux.HandleFunc("POST /auth/me/experiences", authn.Require(experiences))
	mux.HandleFunc("POST /auth/me/filter-preferences", authn.Require(saveFilters))
	mux.HandleFunc("GET /auth/me/page-filter-preferences", authn.Require(pageFilters))
	mux.HandleFunc("POST /auth/me/page-filter-preferences", authn.Require(pageFilters))
}

func saveGameSettings(w http.ResponseWriter, r *http.Request, a account.Accounts, p *account.Principal, input *dto.UserGameSettings) {
	if input.Enabled == nil || input.NewContacts == nil || input.Met == nil || input.ExcludeAfterSecondMeeting == nil ||
		*input.Enabled != (*input.NewContacts || *input.Met) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	settings := bson.M{
		"enabled": *input.Enabled, "newContacts": *input.NewContacts, "met": *input.Met,
		"excludeAfterSecondMeeting": *input.ExcludeAfterSecondMeeting,
	}
	result, err := a.DB.Collection("users").UpdateOne(r.Context(),
		bson.M{"userId": p.User["userId"], "profileStatus": "public"},
		bson.M{"$set": bson.M{"gameSettings": settings}})
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if result.MatchedCount == 0 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if result.ModifiedCount > 0 && api.GameEnabled(p.User) != *input.Enabled {
		p.User["gameSettings"] = settings
		if err := affinity.UserChanged(r.Context(), a.DB, p.User); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}
}

func saveFilters(w http.ResponseWriter, r *http.Request, a account.Accounts, p *account.Principal) {
	var input dto.UserFilterPreferencesRequest
	if json.NewDecoder(r.Body).Decode(&input) != nil {
		w.WriteHeader(400)
		return
	}
	id, _ := p.User["userId"].(string)
	if input.GameSettings != nil {
		if input.FilterPreferences != nil || input.UserID != id || id == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		saveGameSettings(w, r, a, p, input.GameSettings)
		return
	}
	if err := repository.SavePreferences(r.Context(), a.DB, id, input.FilterPreferences); err != nil {
		w.WriteHeader(503)
	}
}

func realtime(w http.ResponseWriter, r *http.Request, a account.Accounts, p *account.Principal) {
	var query struct{ UserID, Cursor string }
	if json.NewDecoder(r.Body).Decode(&query) != nil {
		w.WriteHeader(400)
		return
	}
	result, err := service.Realtime(r.Context(), a, p, query.Cursor)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	if result != nil {
		bootstrap.JSON(w, 200, result)
	}
}
