package service

import (
	"net/http"
	"testing"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	events "github.com/fssrepository/myscoutee-backend/go/domain/events/service"
	repo "github.com/fssrepository/myscoutee-backend/go/domain/payments/repository"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestJoinCashOnly(t *testing.T) {
	for _, tc := range []struct {
		provider string
		status   int
	}{{"stripe", 409}, {"barion", 409}, {"", 200}, {"error", 503}} {
		reply := payRows(bson.M{"payment": bson.M{"providerId": tc.provider}})
		if tc.provider == "error" {
			reply = testdb.Failure()
		}
		failure := requireCashOnly(t.Context(), testdb.Offline(t, reply).DB, false)
		if failure == nil && tc.status != 200 || failure != nil && failure.Status != tc.status {
			t.Error(tc, failure)
		}
	}
	config := stripeDemoConfig
	interceptSimulator(t, func(*http.Request) string { return config })
	req := EventActionRequest{BookingConfirmed: true, CheckoutRequest: dto.CheckoutRequest{TotalAmount: 10, CheckoutState: "confirmed"}}
	for _, tc := range []struct {
		body   string
		status int
	}{{stripeDemoConfig, 409}, {"{}", 502}, {`{"provider":"none"}`, 400}} {
		config = tc.body
		if _, failure := JoinCheckout(t.Context(), nil, true, nil, nil, req); failure == nil || failure.Status != tc.status {
			t.Fatal(tc, failure)
		}
	}
	req.PaymentSessionID = "s"
	if _, failure := JoinCheckout(t.Context(), nil, true, bson.M{"userId": "u"}, nil, req); failure == nil || failure.Status != 400 {
		t.Fatal(failure)
	}
}

func TestEventSessionOwnershipAndSyncedBooking(t *testing.T) {
	ctx := t.Context()
	user := bson.M{"userId": "u"}
	for _, tc := range []struct {
		row    bson.M
		status int
	}{{bson.M{"userId": "other"}, 403}, {bson.M{"userId": "u", "sourceId": "other"}, 403}, {bson.M{"userId": "u", "sourceId": "e"}, 200}} {
		if _, status := EventPayment(ctx, testdb.Offline(t, payRows(tc.row)).DB, "s", "u", "e"); status != tc.status {
			t.Fatal(tc, status)
		}
	}
	if row, status := EventPayment(ctx, payHistoryDB(t).DB, "s", "u", "e"); row != nil || status != 200 {
		t.Fatal(row, status)
	}
	if status := RecordSyncedBooking(ctx, nil, user, nil, nil); status != 200 {
		t.Fatal(status)
	}
	payment := bson.M{"_id": "p", "bookingStatus": "joined", "refundStatus": "partial"}
	q := &dto.EventSyncRequest{NextSlot: &shared.EventSlotOccurrence{ID: new(" s "), StartAtISO: new("start")}, EndAtISO: new("end"), Pricing: &shared.PricingConfig{}}
	if status := RecordSyncedBooking(ctx, payHistoryDB(t).DB, user, payment, q); status != 200 || payment["slotSourceId"] != "s" || payment["bookingStartAtIso"] != "start" || payment["bookingEndAtIso"] != "end" || text(payment, "joinedAtIso") == "" || payment["refundStatus"] != "partial" {
		t.Fatal(status, payment)
	}
	first := payment["joinedAtIso"]
	if status := RecordSyncedBooking(ctx, payHistoryDB(t).DB, user, payment, &dto.EventSyncRequest{}); status != 200 || payment["joinedAtIso"] != first || payment["slotSourceId"] != nil {
		t.Fatal(status, payment)
	}
}

func TestBasketUpdateRecipients(t *testing.T) {
	box := &refundOutbox{}
	user := bson.M{"userId": "u"}
	plan := &events.JoinPlan{Event: bson.M{"creatorUserId": "u"}}
	if err := notifyBasketUpdate(t.Context(), box, plan, user); err != nil || len(box.intents) != 0 {
		t.Fatal(err)
	}
	plan.Before = bson.M{"admins": []string{"u", "host", "host"}}
	for _, reason := range []string{"approval", "waitlist", "join"} {
		plan.Kind = reason
		if err := notifyBasketUpdate(t.Context(), box, plan, user); err != nil {
			t.Fatal(err)
		}
		got := box.intents[len(box.intents)-1]
		if reason == "join" {
			reason = ""
		}
		if len(got.RecipientUserIDs) != 1 || got.RecipientUserIDs[0] != "host" || got.Payload["pendingReason"] != reason {
			t.Fatal(got)
		}
	}
}

type joinFixture struct {
	event, member, payment, basket bson.M
	fail                           string
}

func newJoinFixture() *joinFixture {
	return &joinFixture{
		event:   bson.M{"sourceId": "ev", "creatorUserId": "host", "startAtIso": "2099-01-01T10:00:00Z"},
		member:  bson.M{"userId": "u", "status": "accepted"},
		payment: bson.M{"_id": "p", "sourceId": "ev", "userId": "u", "checkoutSessionId": "s", "status": "authorized"},
	}
}
func (f *joinFixture) database(t *testing.T) *testdb.Mock {
	db := payHistoryDB(t)
	fallback := db.Respond
	basketUpdates, memberReads := 0, 0
	db.Respond = func(cmd string, body bson.M) bson.D {
		collection, _ := body[cmd].(string)
		filter, _ := body["filter"].(bson.M)
		projection, _ := body["projection"].(bson.M)
		if f.fail == cmd+" "+collection {
			return testdb.Failure()
		}
		switch cmd {
		case "find":
			switch collection {
			case "events":
				if filter["sourceId"] == "ev" && f.event["parentEventId"] == "ev" {
					return payRows(bson.M{"sourceId": "ev", "startAtIso": "2099-01-01T10:00:00Z"})
				}
				if f.fail == "reprice" && projection["paymentDeadlineHours"] != nil {
					return testdb.Failure()
				}
				if f.fail == "join" && projection["full"] != nil {
					return testdb.Failure()
				}
				if f.event != nil {
					return payRows(f.event)
				}
			case "accessPolicyDefinitions":
				return payRows(bson.M{"resourceType": "event", "permission": "join", "required": bson.A{"actorMatchesSubject"}})
			case "activityMembers":
				if filter["eventVipInvitation"] != nil {
					return payRows()
				}
				if filter["userId"] != nil && projection == nil {
					memberReads++
					if memberReads == 2 {
						if f.fail == "apply" {
							return testdb.Failure()
						}
						if f.member["status"] != "accepted" {
							return payRows(bson.M{"status": "suppressed"})
						}
					}
				}
				if f.member != nil {
					return payRows(f.member)
				}
			case "payments":
				if f.payment != nil {
					return payRows(f.payment)
				}
			case "users":
				if filter["blockedUserIds"] == nil {
					if f.fail == "finalize" && filter["deletedAtIso"] == nil {
						return testdb.Failure()
					}
					return payRows(bson.M{"userId": "u"})
				}
			case repo.BasketItems:
				if f.basket != nil {
					return payRows(f.basket)
				}
			}
		case "update":
			if collection == repo.BasketItems {
				basketUpdates++
				if f.fail == "second basket update" && basketUpdates == 3 || f.fail == "third basket update" && basketUpdates == 5 {
					return testdb.Failure()
				}
				return testdb.Written(0)
			}
		}
		return fallback(cmd, body)
	}
	return db
}

func TestJoinCheckoutOffline(t *testing.T) {
	for _, tc := range []struct {
		name, state, member, fail string
		items, paid               bool
		want                      string
		code                      int
	}{
		{"already hosting", "", "host", "", false, false, "unchanged", 200},
		{"no event", "", "none", "", false, false, "", 404},
		{"session lookup", "", "accepted", "find payments", false, true, "", 503},
		{"reprice", "waiting", "pending", "reprice", true, false, "", 503},
		{"save", "waiting", "pending", "insert " + repo.BasketItems, true, false, "", 503},
		{"update", "confirmed", "accepted", "update " + repo.BasketItems, false, false, "", 503},
		{"membership", "", "accepted", "apply", false, false, "", 503},
		{"finalize", "", "accepted", "finalize", false, false, "", 503},
		{"persist", "", "accepted", "update payments", false, true, "", 503},
		{"paid", "confirmed", "accepted", "", true, true, "accepted", 200},
		{"no session", "", "accepted", "", false, false, "accepted", 200},
		{"waitlist", "waiting", "pending", "", true, false, "pending", 200},
		{"approval", "approval-pending", "pending", "outbox", true, false, "", 503},
		{"draft", "draft", "pending", "", true, false, "pending", 200},
		{"no items", "confirmed", "pending", "", false, false, "pending", 200},
		{"new", "", "suppressed", "", false, false, "pending", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newJoinFixture()
			f.fail = tc.fail
			f.member["status"] = tc.member
			switch tc.member {
			case "host":
				f.event["creatorUserId"] = "u"
			case "none":
				f.event = nil
			}
			req := EventActionRequest{BookingConfirmed: tc.name != "no items", CheckoutRequest: dto.CheckoutRequest{SourceID: "ev", CheckoutState: tc.state}}
			if tc.items {
				req.BasketItems = []*dto.CheckoutBasketItem{nil, {Kind: "event"}}
			}
			if tc.paid {
				req.PaymentSessionID = "s"
				req.TotalAmount = 5
			}
			box := &refundOutbox{fail: tc.fail == "outbox"}
			got, failure := JoinCheckout(t.Context(), f.database(t).DB, true, bson.M{"userId": "u"}, box, req)
			if tc.code == 200 {
				if failure != nil || got == nil || got.Result["membershipStatus"] != tc.want {
					t.Fatal(got, failure)
				}
				if tc.name == "waitlist" && len(box.intents) != 1 {
					t.Fatal(box.intents)
				}
			} else if failure == nil || failure.Status != tc.code {
				t.Fatal(got, failure)
			}
		})
	}
}

func TestFulfillWebhookFromStoredPayment(t *testing.T) {
	for _, tc := range []struct {
		name, fail string
		code       int
		membership string
	}{
		{"user", "find users", 503, ""}, {"missing user", "", 200, ""}, {"missing session", "", 200, ""},
		{"basketItems", "", 503, ""}, {"pricingSummaryRows", "", 503, ""}, {"lineItems", "", 503, ""},
		{"transient", "find events", 503, ""}, {"already joined", "", 503, ""}, {"cancelled", "", 200, ""},
		{"pending", "", 200, "pending"}, {"basket failure", "third basket update", 503, ""}, {"accepted", "", 200, "accepted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newJoinFixture()
			f.fail = tc.fail
			p := f.payment
			pair := bson.M{"subEventId": "item", "resourceType": "car", "kind": "resource", "id": "r"}
			p["basketItems"] = bson.A{nil, bson.M{}, bson.M{"subEventId": "item"}, pair, pair}
			switch tc.name {
			case "missing session":
				delete(p, "checkoutSessionId")
			case "basketItems", "pricingSummaryRows", "lineItems":
				p[tc.name] = bson.A{1}
			case "already joined":
				p["bookingStatus"] = "joined"
				f.event = nil
			case "cancelled":
				f.event["cancelledAtIso"] = "x"
			case "pending":
				f.member["status"] = "pending"
			}
			db := f.database(t)
			if tc.name == "missing user" {
				db = testdb.Offline(t, payRows(), payRows(p))
			}
			user, got, status := FulfillWebhook(t.Context(), db.DB, true, &refundOutbox{}, p)
			if status != tc.code || tc.membership == "" && got != nil || tc.membership != "" && (user["userId"] != "u" || got == nil || got.Result["membershipStatus"] != tc.membership) {
				t.Fatal(status, got, user)
			}
		})
	}
}
