package service

import (
	"context"
	"crypto/rand"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/fssrepository/myscoutee-base/server/go/common/util"
)

// Checkout collects the card and handles 3DS. Only the server reads the
// expanded SetupIntent. The browser never supplies a Customer or card ID.
type stripeSetupSession struct {
	ID, Mode, Status, Customer string
	Reference                  string `json:"client_reference_id"`
	Setup                      *struct {
		ID, Status, Customer string
		Method               *struct {
			ID, Type, Customer string
			Billing            struct{ Name string } `json:"billing_details"`
			Card               struct {
				Brand, Last4 string
				Month        int `json:"exp_month"`
				Year         int `json:"exp_year"`
			}
		} `json:"payment_method"`
	} `json:"setup_intent"`
}

func (stripeProcessor) hostedOrigin() string { return "https://checkout.stripe.com" }

func (g stripeProcessor) startRegistration(ctx context.Context, request registrationRequest) (gatewayRegistration, int) {
	id, deadline := request.ID, request.Deadline
	// Stripe accepts a 30 minute to 24 hour window. Leave room for transit.
	expires := min(time.Now().Add(24*time.Hour).Unix(), max(deadline.Unix(), time.Now().Add(31*time.Minute).Unix()))
	cancelKey := rand.Text()
	values := url.Values{
		"mode":                    {"setup"},
		"payment_method_types[0]": {"card"},
		"currency":                {"eur"},
		"customer_creation":       {"always"},
		"client_reference_id":     {id},
		"expires_at":              {strconv.FormatInt(expires, 10)},
		"success_url":             {g.publicURL + "/game?payment=success"},
		"cancel_url":              {g.publicURL + "/api/payment-methods/hosted?cancel=" + cancelKey},
	}
	// The unexpanded setup_intent in a creation response can be a string.
	var session struct {
		ID, URL, Status string
		ExpiresAt       int64 `json:"expires_at"`
	}
	if status := g.stripe(ctx, "checkout/sessions", values, "myscoutee:registration:"+id, &session); status != 200 {
		return gatewayRegistration{}, status
	}
	if !validHostedURL(g.hostedOrigin(), session.URL) ||
		!stripeResource(session.ID) || !strings.HasPrefix(session.ID, "cs_") || session.Status != "open" || session.ExpiresAt <= time.Now().Unix() {
		return gatewayRegistration{}, 502
	}
	return gatewayRegistration{PublicURL: g.publicURL, CancelKey: cancelKey, ID: session.ID, URL: session.URL, Provider: "stripe", Status: "pending", ExpiresAt: util.ISO(time.Unix(session.ExpiresAt, 0))}, 200
}

func (g stripeProcessor) registration(ctx context.Context, request registrationRequest, cancel bool) (gatewayRegistration, int) {
	id, sessionID := request.ID, request.GatewayID
	if !stripeResource(sessionID) || !strings.HasPrefix(sessionID, "cs_") || id == "" {
		return gatewayRegistration{}, 502
	}
	path := "checkout/sessions/" + sessionID
	var session stripeSetupSession
	if status := g.stripe(ctx, path+"?expand%5B%5D=setup_intent.payment_method", nil, "", &session); status != 200 {
		return gatewayRegistration{}, status
	}
	if session.ID != sessionID || session.Mode != "setup" || session.Reference != id {
		return gatewayRegistration{}, 502
	}
	result := gatewayRegistration{ID: session.ID, Provider: "stripe"}
	switch session.Status {
	case "expired":
		result.Status = "expired"
	case "open":
		result.Status = "pending"
		if cancel {
			var expired struct{ ID, Status string }
			if status := g.stripe(ctx, path+"/expire", url.Values{}, "myscoutee:cancel:"+id, &expired); status != 200 || expired.ID != sessionID || expired.Status != "expired" {
				return gatewayRegistration{}, 502
			}
			result.Status = "cancelled"
		}
	case "complete":
		setup := session.Setup
		if setup == nil || !strings.HasPrefix(setup.ID, "seti_") || !strings.HasPrefix(session.Customer, "cus_") || setup.Customer != session.Customer {
			return gatewayRegistration{}, 502
		}
		switch setup.Status {
		case "canceled":
			result.Status = "cancelled"
		case "processing", "requires_action":
			result.Status = "pending"
		case "succeeded":
			method := setup.Method
			if method == nil || method.Type != "card" || !strings.HasPrefix(method.ID, "pm_") || method.Customer != session.Customer || len(method.Card.Last4) != 4 {
				return gatewayRegistration{}, 502
			}
			result.Status = "completed"
			result.Customer, result.ProviderToken = session.Customer, method.ID
			result.Last4, result.Brand, result.CardholderName = method.Card.Last4, method.Card.Brand, method.Billing.Name
			result.ExpiryMonth, result.ExpiryYear = method.Card.Month, method.Card.Year
		default:
			result.Status = "failed"
		}
	default:
		return gatewayRegistration{}, 502
	}
	return result, 200
}
