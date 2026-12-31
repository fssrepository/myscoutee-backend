package controller

import (
	"encoding/json"
	"net/http"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/accounts/service"
	chat "github.com/fssrepository/myscoutee-backend/go/domain/chat/service"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
)

func RegisterModeration(mux *http.ServeMux, authn *auth.Auth, client redis.Client) {
	submit := authn.Require(submitModeration(client, authn.RequestMessage))
	mux.HandleFunc("POST /auth/me/feedback", submit)
	mux.HandleFunc("POST /auth/me/report-user", submit)
}

func submitModeration(client redis.Client, message func(*mongo.Database, *http.Request, string) *string) auth.AuthHandler {
	return func(w http.ResponseWriter, r *http.Request, a account.Accounts, p *account.Principal) {
		submissions := service.ModerationSubmission{ReportEvidence: chat.ReportEvidence, Accounts: a, Profile: p.User, Redis: client}
		var result bson.M
		var err error
		if r.URL.Path == "/auth/me/feedback" {
			var input *dto.UserFeedbackSubmitRequest
			if json.NewDecoder(r.Body).Decode(&input) != nil || input == nil {
				w.WriteHeader(400)
				return
			}
			result, err = submissions.Feedback(r.Context(), *input)
		} else {
			var input *dto.UserReportUserSubmitRequest
			if json.NewDecoder(r.Body).Decode(&input) != nil || input == nil {
				w.WriteHeader(400)
				return
			}
			result, err = submissions.Report(r.Context(), *input)
		}
		if err != nil {
			w.WriteHeader(503)
			return
		}
		if key, ok := result["message"].(string); ok {
			result["message"] = message(a.DB, r, key)
		}
		bootstrap.JSON(w, 200, result)
	}
}
