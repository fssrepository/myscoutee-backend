package controller

import (
	"context"
	moderation "github.com/fssrepository/myscoutee-backend/go/domain/administration/service"
	"github.com/fssrepository/myscoutee-backend/go/domain/payments/service"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"net/http"
	"strings"
)

func registerSimulator(mux *http.ServeMux, authn paymentAuth, access func(context.Context, *mongo.Database, *string, bool) (service.GatewayConfigurationAccess, int)) {
	handle := func(path string, authorization bool) {
		mux.HandleFunc("POST /admin/payment-simulator/"+path, authn.Require(func(w http.ResponseWriter, r *http.Request, a account.Accounts, p *account.Principal) {
			id := p.UserID
			if p.User["accountUserId"] != nil {
				id, _ = p.User["accountUserId"].(string)
			}
			if !a.Demo || !p.Admin || p.UserID == "" || !strings.HasPrefix(strings.TrimSpace(id), "admin-demo-") {
				w.WriteHeader(403)
				return
			}
			admin, status := moderation.ResolveAdmin(r.Context(), a, p, p.UserID)
			if status != 200 {
				w.WriteHeader(status)
				return
			}
			result, status := access(r.Context(), a.DB, admin.Group, authorization)
			if status != 200 {
				w.WriteHeader(status)
				return
			}
			bootstrap.JSON(w, 200, result)
		}))
	}
	handle("configuration-access", false)
	handle("authorization-access", true)
}
