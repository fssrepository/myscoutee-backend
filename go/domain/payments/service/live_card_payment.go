package service

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"time"

	"github.com/fssrepository/myscoutee-base/server/go/common/util"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// Coordinate the browser and callbacks across server instances. A poll
// reservation does not change the business version of a payment.
func reserveStateRead(ctx context.Context, db *mongo.Database, collection string, row bson.M, processor registrationGateway) int {
	limited, ok := processor.(statePoller)
	if !ok {
		return 200
	}
	now := time.Now()
	filter := bson.M{"provider": row["provider"], "$or": bson.A{
		bson.M{"nextGatewayReadAt": bson.M{"$exists": false}},
		bson.M{"nextGatewayReadAt": bson.M{"$lte": now}},
	}}
	if collection == registrations {
		filter["gatewayRegistrationId"] = row["gatewayRegistrationId"]
	} else {
		filter["checkoutSessionId"] = row["checkoutSessionId"]
	}
	next := now.Add(limited.pollInterval())
	result, err := db.Collection(collection).UpdateOne(ctx, filter, bson.M{"$set": bson.M{"nextGatewayReadAt": next}})
	if err != nil {
		return 503
	}
	if result.MatchedCount == 0 {
		return 429
	}
	row["nextGatewayReadAt"] = next
	return 200
}

// Only the provider can confirm an authenticated payment. The existing member
// poll also covers a delayed webhook or a Stripe shop without a signing secret.
func refreshLiveAuthorization(ctx context.Context, db *mongo.Database, row bson.M) error {
	id, provider := text(row, "gatewayAuthorizationId"), text(row, "provider")
	if id == "" {
		return nil
	}
	g, code := resolveGateway(ctx, db, false, provider, true)
	if code != 200 {
		return errors.New("payment provider unavailable")
	}
	if code := reserveStateRead(ctx, db, "payments", row, g); code == 429 {
		return nil
	} else if code != 200 {
		return errors.New("payment state unavailable")
	}
	result, code := g.authorization(ctx, text(row, "gatewaySessionId"), id, "", "", nil)
	// A concurrent provider callback can consume the same polling window.
	if code == 429 {
		return nil
	}
	if code != 200 {
		return errors.New("payment verification failed")
	}
	if result.Status == "customer_action_required" || result.Status == "authorization_pending" {
		return nil
	}
	transition, code := applyGatewayAuthorization(ctx, db, nil, text(row, "checkoutSessionId"), result, "")
	if code != 200 {
		return errors.New("payment state conflict")
	}
	maps.Copy(row, transition.payment)
	return nil
}

func registrationProcessor(ctx context.Context, db *mongo.Database, demo bool, provider string) (registrationGateway, int) {
	if demo {
		if !demoSimulator(demo) {
			return nil, 503
		}
		return simulatorRegistrar{}, 200
	}
	return resolveGateway(ctx, db, false, provider, true)
}

// A detached provider callback must release an outstanding hold even when
// the member has already closed the original browser tab.
func registrationCallback(ctx context.Context, db *mongo.Database, provider, id string) (bool, int) {
	var reg bson.M
	err := db.Collection(registrations).FindOne(ctx, bson.M{"gatewayRegistrationId": id, "provider": provider}).Decode(&reg)
	if err == mongo.ErrNoDocuments {
		return false, 200
	}
	if err != nil {
		return false, 503
	}
	if reg["status"] != "pending" {
		return true, 200
	}
	uid := text(reg, "userId")
	lock := cardLock(uid)
	lock.Lock()
	defer lock.Unlock()
	if err := db.Collection(registrations).FindOne(ctx, bson.M{"_id": reg["_id"]}).Decode(&reg); err != nil {
		return true, 503
	}
	_, code := refreshRegistration(ctx, db, reg, false, false)
	return true, code
}

// A provider's cancel return is separate from the handoff capability.
// Verify the session with the provider before changing local state.
func CancelHostedRegistration(ctx context.Context, db *mongo.Database, key string) int {
	if len(key) < 26 || len(key) > 64 || !livePaymentsEnabled() {
		return 404
	}
	var row bson.M
	err := db.Collection(registrations).FindOne(ctx, bson.M{"gatewayCancelKey": key, "status": "pending", "consentedAtIso": bson.M{"$exists": true}}).Decode(&row)
	if err == mongo.ErrNoDocuments {
		return 404
	}
	if err != nil {
		return 503
	}
	_, code := CardRegistration(ctx, db, text(row, "userId"), paymentID(row), false, nil, true)
	return code
}

// A short-lived, opaque URL is the only credential needed by the hosted
// provider frame. Never put customer references, PANs or merchant keys in it.
func hostedURL(public string) (string, string) {
	key := rand.Text()
	return key, public + "/api/payment-methods/hosted?key=" + key
}

type HostedAction struct {
	Redirect, Challenge, Provider, Origin string
	Hold                                  *verificationHold
}

func HostedPayment(ctx context.Context, db *mongo.Database, key string, confirm bool) (HostedAction, int) {
	if len(key) < 26 || len(key) > 64 || !livePaymentsEnabled() {
		return HostedAction{}, 404
	}
	var row bson.M
	filter := bson.M{"gatewayActionKey": key, "status": "pending"}
	err := db.Collection(registrations).FindOne(ctx, filter).Decode(&row)
	if err == mongo.ErrNoDocuments {
		return hostedChallenge(ctx, db, key, confirm)
	}
	if err != nil {
		return HostedAction{}, 503
	}
	action, code := registrationNotice(row, time.Now())
	if code != 200 || !confirm {
		return action, code
	}
	lock := cardLock(text(row, "userId"))
	lock.Lock()
	defer lock.Unlock()
	g, code := resolveGateway(ctx, db, false, text(row, "provider"), true)
	if code != 200 {
		return HostedAction{}, code
	}
	if !validHostedURL(g.hostedOrigin(), text(row, "gatewayRedirectUrl")) {
		return HostedAction{}, 409
	}
	result, err := db.Collection(registrations).UpdateOne(ctx, filter, bson.M{"$set": bson.M{"consentedAtIso": util.ISO(time.Now())}, "$inc": bson.M{"version": 1}})
	if err != nil {
		return HostedAction{}, 503
	}
	if result.MatchedCount != 1 {
		return HostedAction{}, 409
	}
	action.Redirect = text(row, "gatewayRedirectUrl")
	return action, 200
}

// The initial frame may see the hold, but never the merchant redirect or the token.
func registrationNotice(row bson.M, now time.Time) (HostedAction, int) {
	deadline := util.ParseInstant(text(row, "expiresAtIso"))
	if deadline == nil || !deadline.After(now) || text(row, "gatewayRedirectUrl") == "" {
		return HostedAction{}, 410
	}
	var action HostedAction
	if row["verificationHold"] != nil {
		raw, err := bson.Marshal(row["verificationHold"])
		if err != nil {
			return HostedAction{}, 503
		}
		action.Hold = &verificationHold{}
		if bson.Unmarshal(raw, action.Hold) != nil || action.Hold.Amount <= 0 || action.Hold.Currency == "" {
			return HostedAction{}, 503
		}
	}
	return action, 200
}

func hostedChallenge(ctx context.Context, db *mongo.Database, key string, confirm bool) (HostedAction, int) {
	filter := bson.M{"gatewayActionKey": key, "status": "customer_action_required"}
	var row bson.M
	err := db.Collection("payments").FindOne(ctx, filter).Decode(&row)
	if err == mongo.ErrNoDocuments {
		return HostedAction{}, 404
	}
	if err != nil {
		return HostedAction{}, 503
	}
	lock := cardLock(text(row, "userId"))
	lock.Lock()
	defer lock.Unlock()
	started := util.ParseInstant(text(row, "createdDate"))
	if started == nil || time.Since(*started) > 5*time.Minute {
		return HostedAction{}, 410
	}
	provider := text(row, "provider")
	g, code := resolveGateway(ctx, db, false, provider, true)
	if code != 200 {
		return HostedAction{}, code
	}
	processor, ok := g.(challengeProcessor)
	if !ok {
		return HostedAction{}, 409
	}
	if !confirm {
		return HostedAction{Provider: provider, Origin: g.hostedOrigin(), Challenge: text(row, "gatewayChallenge")}, 200
	}
	// Check the capability again under the lock to reject double submits.
	if err = db.Collection("payments").FindOne(ctx, filter).Err(); err != nil {
		return HostedAction{}, 409
	}
	if code := processor.completeChallenge(ctx, text(row, "gatewayAuthorizationId")); code != 200 {
		return HostedAction{}, code
	}
	_, err = db.Collection("payments").UpdateOne(ctx, filter, bson.M{"$unset": bson.M{"gatewayChallenge": "", "gatewayActionKey": "", "gatewayActionUrl": ""}, "$inc": bson.M{"version": 1}})
	if err != nil {
		return HostedAction{}, 503
	}
	if err := refreshLiveAuthorization(ctx, db, row); err != nil {
		return HostedAction{}, 502
	}
	return HostedAction{}, 204
}
