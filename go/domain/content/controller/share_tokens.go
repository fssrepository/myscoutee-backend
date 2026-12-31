package controller

import (
	"encoding/json"
	"net/http"

	"github.com/fssrepository/myscoutee-backend/go/domain/content/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/content/service"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
)

type contentAuth interface {
	Require(auth.AuthHandler) http.HandlerFunc
}

func RegisterShareTokens(mux *http.ServeMux, a contentAuth) {
	mux.HandleFunc("POST /share-tokens", a.Require(func(w http.ResponseWriter, r *http.Request, accounts account.Accounts, _ *account.Principal) {
		var input *struct {
			dto.ShareTokenCreateRequest
			SourceEntityID string `json:"sourceEntityId"`
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil || input == nil {
			w.WriteHeader(400)
			return
		}
		token, err := service.CreateToken(r.Context(), accounts.DB, input.ShareTokenCreateRequest)
		if input.Kind == "adminHelp" && input.SourceEntityID != "" {
			// A report can still open either link if the other token could not be saved.
			input.EntityID = input.SourceEntityID
			source, sourceErr := service.CreateToken(r.Context(), accounts.DB, input.ShareTokenCreateRequest)
			if err != nil && sourceErr != nil {
				w.WriteHeader(503)
				return
			}
			bootstrap.JSON(w, 200, map[string]string{"token": token, "sourceToken": source})
			return
		}
		if err != nil {
			w.WriteHeader(503)
			return
		}
		bootstrap.JSON(w, 200, map[string]string{"token": token})
	}))
	mux.HandleFunc("GET /share-tokens/resolve", a.Require(func(w http.ResponseWriter, r *http.Request, accounts account.Accounts, _ *account.Principal) {
		q := r.URL.Query()
		if !q.Has("token") {
			w.WriteHeader(400)
			return
		}
		result, err := service.ResolveToken(r.Context(), accounts.DB, q.Get("token"))
		if err != nil {
			w.WriteHeader(503)
			return
		}
		if result == nil {
			w.WriteHeader(200)
			return
		}
		bootstrap.JSON(w, 200, result)
	}))
}
