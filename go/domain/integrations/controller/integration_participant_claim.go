package controller

import (
	"context"
	profiles "github.com/fssrepository/myscoutee-backend/go/domain/accounts/service"
	affinity "github.com/fssrepository/myscoutee-backend/go/domain/affinity/service"
	contentdto "github.com/fssrepository/myscoutee-backend/go/domain/content/dto"
	content "github.com/fssrepository/myscoutee-backend/go/domain/content/service"
	"github.com/fssrepository/myscoutee-backend/go/domain/integrations/service"
	payments "github.com/fssrepository/myscoutee-backend/go/domain/payments/service"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	auth "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	admin "github.com/fssrepository/myscoutee-base/server/go/domain/administration/api"
	telemetry "github.com/fssrepository/myscoutee-base/server/go/domain/administration/service"
	notify "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/api"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"net/http"
	"net/url"
	"strings"
)

func RegisterParticipantInvites(mux *http.ServeMux, a *auth.Auth, client redis.Client) {
	mux.HandleFunc("POST /auth/me/partner-invite/link", a.Require(participantLink))
	mux.HandleFunc("POST /auth/me/partner-invite/claim", a.Require(participantClaim(client, service.ClaimParticipant)))
}

func participantLink(w http.ResponseWriter, r *http.Request, accounts account.Accounts, p *account.Principal) {
	w.Header().Set("Cache-Control", "no-store")
	var request struct {
		Kind      string `json:"ownerType"`
		ID        string `json:"entityId"`
		AssetType string `json:"assetType"`
	}
	if bootstrap.DecodeJSON(r.Body, &request) != nil {
		w.WriteHeader(400)
		return
	}
	if request.Kind == "asset" {
		if strings.TrimSpace(request.ID) == "" {
			w.WriteHeader(400)
			return
		}
		code, err := payments.AffiliateCode(r.Context(), accounts.DB, p.UserID)
		if err != nil {
			w.WriteHeader(503)
			return
		}
		token, err := content.CreateToken(r.Context(), accounts.DB, contentdto.ShareTokenCreateRequest{
			Kind: request.Kind, EntityID: request.ID, AssetType: request.AssetType,
		})
		if err != nil {
			w.WriteHeader(503)
			return
		}
		query := url.Values{"affiliate": {code}, "sharedAsset": {token}}
		bootstrap.JSON(w, 200, bson.M{"url": "/game?" + query.Encode()})
		return
	}
	result, status := service.ExternalLink(r.Context(), accounts.DB, p.User, request.Kind, request.ID)
	if status != 200 {
		w.WriteHeader(status)
		return
	}
	bootstrap.JSON(w, 200, result)
}

type claimFunc func(context.Context, *mongo.Database, bson.M, string, notify.NotificationDelivery) (service.ClaimResult, int)

func participantClaim(client redis.Client, claim claimFunc) auth.AuthHandler {
	return func(w http.ResponseWriter, r *http.Request, accounts account.Accounts, p *account.Principal) {
		w.Header().Set("Cache-Control", "no-store")
		var request struct {
			Token string `json:"token"`
		}
		if bootstrap.DecodeJSON(r.Body, &request) != nil {
			w.WriteHeader(400)
			return
		}
		ctx := r.Context()
		result, code := claim(ctx, accounts.DB, p.User, request.Token, accounts.Roles().Outbox)
		if code != 200 {
			w.WriteHeader(code)
			return
		}
		id, _ := result.Response["eventId"].(string)
		if result.ChangedUser != "" {
			event := admin.AdminTelemetryEvent{EventKey: "event.member.joined", Domain: "events", EntityID: id, ActorUserID: result.ChangedUser}
			if result.InvitedBy != "" {
				amount := int64(1)
				event.EventKey, event.ActorUserID, event.Amount = "event.member.invited", result.InvitedBy, &amount
			} else if affinity.EventMembersChanged(ctx, accounts.DB, id, result.ChangedUser) != nil {
				w.WriteHeader(503)
				return
			}
			telemetry.Record(ctx, client, accounts.Demo, nil, event)
			if profiles.RefreshEventCounters(ctx, accounts.DB, []string{result.ChangedUser}) != nil {
				w.WriteHeader(503)
				return
			}
		}
		bootstrap.JSON(w, 200, result.Response)
	}
}
