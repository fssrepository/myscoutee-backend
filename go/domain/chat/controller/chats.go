package controller

import (
	"encoding/json"
	"net/http"

	profiles "github.com/fssrepository/myscoutee-backend/go/domain/accounts/service"
	chats "github.com/fssrepository/myscoutee-backend/go/domain/chat/service"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	events "github.com/fssrepository/myscoutee-backend/go/domain/events/service"
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/service"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	"github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	chat "github.com/fssrepository/myscoutee-base/server/go/domain/chat/controller"
)

func RegisterChats(mux *http.ServeMux, auth *auth.Auth, state chat.ChatState) {
	mux.HandleFunc("POST /activities/chats/invite-candidates", auth.Require(chatInviteCandidates))
	mux.HandleFunc("GET /activities/chats/{chatId}/shared-messages", auth.Require(sharedMessages(state)))
	mux.HandleFunc("POST /activities/chats/{chatId}/members", auth.Require(addMembers(state)))
}

func chatInviteCandidates(w http.ResponseWriter, r *http.Request, a service.Accounts, p *service.Principal) {
	var q dto.InviteCandidatesRequest
	if json.NewDecoder(r.Body).Decode(&q) != nil || q.OwnerType != "chat" || q.OwnerID == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	actor, status := groups.Actor(r.Context(), a.DB, p.User)
	if status != http.StatusOK {
		w.WriteHeader(status)
		return
	}
	page, err := events.ChatInviteCandidates(r.Context(), a.DB, actor, q, profiles.GameCard)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	bootstrap.JSON(w, http.StatusOK, page)
}

func sharedMessages(state chat.ChatState) auth.AuthHandler {
	return func(w http.ResponseWriter, r *http.Request, a service.Accounts, p *service.Principal) {
		q := r.URL.Query()
		if !q.Has("userId") {
			w.WriteHeader(400)
			return
		}
		result, status := chats.SharedMessages(r.Context(), state.Chats(a.DB, a.Demo, a.Config.FirebaseEnabled(), p.User), r.PathValue("chatId"), q.Get("kind"))
		if status != 200 {
			w.WriteHeader(status)
			return
		}
		bootstrap.JSON(w, 200, result)
	}
}

func addMembers(state chat.ChatState) auth.AuthHandler {
	return func(w http.ResponseWriter, r *http.Request, a service.Accounts, p *service.Principal) {
		var req struct {
			UserIDs []string `json:"userIds"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(400)
			return
		}
		result, status := chats.AddContactChatMembers(r.Context(), state.Chats(a.DB, a.Demo, a.Config.FirebaseEnabled(), p.User), r.PathValue("chatId"), req.UserIDs)
		if status != 200 {
			w.WriteHeader(status)
			return
		}
		bootstrap.JSON(w, 200, result)
	}
}
