package service

import (
	"cmp"
	"context"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	assets "github.com/fssrepository/myscoutee-backend/go/domain/assets/service"
	content "github.com/fssrepository/myscoutee-backend/go/domain/content/service"
	payments "github.com/fssrepository/myscoutee-backend/go/domain/payments/service"
	platform "github.com/fssrepository/myscoutee-backend/go/domain/platform/service"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
)

func Realtime(ctx context.Context, a base.Accounts, p *base.Principal, cursor string) (bson.M, error) {
	u := p.User
	if u == nil {
		return nil, nil
	}
	account := u
	result := base.RealtimeSnapshot(u)
	result["accountCounters"] = nil
	if parent := text(u, "accountUserId"); parent != "" {
		var err error
		account, err = a.FindUser(ctx, parent)
		if err != nil {
			return nil, err
		}
		if account != nil {
			result["accountCounters"] = menuCounters(account, account, activities(account))
		}
	}
	menu := menuCounters(u, account, activities(u))
	totals, fingerprint := paymentTotals(u)
	result["cursor"] = realtimeCursor(u, menu, cursor, fingerprint)
	result["paymentTotals"] = totals
	result["counters"] = menu
	merged, err := impressions(ctx, a.DB, u)
	if err != nil {
		return nil, err
	}
	result["impressions"] = merged
	tickets, ticketTotal, err := assets.QueryTickets(ctx, a.DB, p.UserID, "upcoming", 0, 18)
	if err != nil {
		return nil, err
	}
	result["offlineTicketSnapshot"] = bson.M{"items": tickets, "total": ticketTotal}
	following := doc(u["following"])
	organizers, err := visibleOrganizers(ctx, a.DB, text(u, "userId"), base.ProfileStrings(following["organizerIds"]))
	if err != nil {
		return nil, err
	}
	result["following"] = bson.M{"organizerIds": organizers, "eventCount": base.Count(following["eventCount"]), "nextExpiryAtIso": following["nextExpiryAtIso"]}
	result["feedCounters"] = bson.M{"revision": 0, "counts": bson.M{}}
	if feed := doc(u["feedCounters"]); feed != nil {
		result["feedCounters"] = bson.M{"revision": feed["revision"], "counts": feed["counts"]}
	}
	result["contentModeration"] = nil
	id := text(u, "userId")
	if strings.EqualFold(text(u, "hostTier"), "admin") || strings.EqualFold(text(u, "statusText"), "admin workspace") || id == "admin-demo-ava" || id == "admin-demo-noel" {
		result["contentModeration"], err = content.Snapshot(ctx, a.DB, "")
		if err != nil {
			return nil, err
		}
	}
	group, err := platform.JobGroup(ctx, a.DB, u)
	if err != nil {
		return nil, err
	}
	codes, rates, err := payments.DisplayEuroRates(ctx, a.DB, group)
	if err != nil {
		return nil, err
	}
	result["paymentCurrencies"] = codes
	result["paymentExchangeRates"] = rates
	result["paymentSummaryCurrency"] = cmp.Or(text(u, "summaryCurrency"), "EUR")
	result["paymentCardsAvailable"], err = payments.CardsAvailable(ctx, a.DB, a.Demo)
	return result, err
}
