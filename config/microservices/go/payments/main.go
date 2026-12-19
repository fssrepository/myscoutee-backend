package main

import (
	"context"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	accounts "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/controller"
	devices "github.com/fssrepository/myscoutee-base/server/go/domain/chat/controller"
	localization "github.com/fssrepository/myscoutee-base/server/go/domain/localization/controller"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"github.com/fssrepository/myscoutee-server/go/common/config"
	profile "github.com/fssrepository/myscoutee-server/go/domain/accounts/service"
	chatconfig "github.com/fssrepository/myscoutee-server/go/domain/chat/config"
	eventsapi "github.com/fssrepository/myscoutee-server/go/domain/events/controller"
	community "github.com/fssrepository/myscoutee-server/go/domain/groups/service"
	paymentconfig "github.com/fssrepository/myscoutee-server/go/domain/payments/config"
	paymentapi "github.com/fssrepository/myscoutee-server/go/domain/payments/controller"
	payments "github.com/fssrepository/myscoutee-server/go/domain/payments/service"
	paymentsprivacy "github.com/fssrepository/myscoutee-server/go/domain/payments/transport"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"net/http"
)

const defaultAPK = "1"

func (a *assembly) register(ctx context.Context, mux *http.ServeMux, db bootstrap.Databases) error {
	if err := paymentsprivacy.RegisterPrivacy(mux, db); err != nil {
		return err
	}
	if err := db.Across(func(database *mongo.Database) error {
		if err := paymentconfig.EnsureBasketIndexes(ctx, database); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return err
	}
	labels, err := localization.Caches(ctx, db)
	if err != nil {
		return err
	}
	auth, err := accounts.NewAuth(ctx, db, labels)
	if err != nil {
		return err
	}
	auth.Notifications = jobs.Routing{Parameters: config.NotificationParameters, Workspaces: community.NotificationWorkspaces}
	chatState := devices.ClientState(auth, db.Redis, chatconfig.Presentation())
	registries := jobs.ScheduledJobs(db, true)
	for _, registry := range registries {
		outbox := jobs.Outbox{DB: registry.DB, Demo: registry.Demo, Firebase: auth.FirebaseEnabled(), Routing: auth.Notifications}
		payments.WatchCancellations(db.Changes[registry.DB], registry, outbox, db.Real == db.Demo, func(ctx context.Context, box jobs.Outbox, profile bson.M, id, uid string) int {
			_, code := eventsapi.ApplyEventRemoval(ctx, box, db.Redis, chatState, profile, id, uid)
			return code
		})
		payments.WatchExchangeRates(db.Changes[registry.DB], registry, outbox)
		payments.WatchCardExpiry(db.Changes[registry.DB], registry, outbox)
		payments.WatchBasketExpiry(db.Changes[registry.DB], registry, auth.Notifications, profile.RefreshEventCounters)
	}
	paymentapi.Register(mux, auth, labels)
	paymentapi.RegisterMethods(mux, auth, db.Demo)
	paymentapi.RegisterEventCheckout(mux, auth, chatState)
	return nil
}
