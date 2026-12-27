package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
)

// A registration is independent of checkout. Only a provider that needs
// temporary authorization returns a hold. The shared flow releases it before
// persisting a reusable card.
type registrationGateway interface {
	startRegistration(context.Context, registrationRequest) (gatewayRegistration, int)
	registration(context.Context, registrationRequest, bool) (gatewayRegistration, int)
}
type statePoller interface {
	pollInterval() time.Duration
}
type verificationReleaser interface {
	releaseVerification(context.Context, string) int
}
type challengeProcessor interface {
	completeChallenge(context.Context, string) int
}

func validHostedURL(origin, target string) bool {
	u, err := url.Parse(target)
	return err == nil && u.User == nil && u.Scheme == "https" && "https://"+u.Host == origin
}

type paymentProcessor interface {
	registrationGateway
	hostedOrigin() string
	prepare(context.Context, *dto.CheckoutRequest, string, string, string) (authorizationResult, int)
	authorization(context.Context, string, string, string, string, *float64) (authorizationResult, int)
	refund(context.Context, string, string, float64, string, string) (refundResult, int)
}
type registrationRequest struct {
	ID, UserID, Provider, GatewayID, Reference, Title string
	Deadline                                          time.Time
}
type verificationHold struct {
	Simulated bool    `json:"simulated,omitempty" bson:"simulated,omitempty"`
	Amount    float64 `json:"amount" bson:"amount"`
	Currency  string  `json:"currency" bson:"currency"`
}
type gatewayRegistration struct {
	Customer, PublicURL, CancelKey                                                    string            `json:"-"`
	Hold                                                                              *verificationHold `json:"verificationHold,omitempty"`
	ID, Provider, Status, URL, ProviderToken, Brand, Last4, CardholderName, ExpiresAt string
	ExpiryMonth, ExpiryYear                                                           int
}

type authorizationResult struct {
	Challenge, ActionKey, RequestID                       string
	Provider, CheckoutID, AuthorizationID, Status         string
	Amount                                                float64
	Currency, ActionURL, CaptureBeforeISO, ProviderStatus string
}
type refundResult struct {
	Provider, AuthorizationID, RefundID, Status string
	Amount                                      float64
	Currency, ProviderStatus                    string
}

func (g paymentGateway) request(ctx context.Context, method, path, body string, headers map[string]string, result any) int {
	req, err := http.NewRequestWithContext(ctx, method, g.endpoint+path, strings.NewReader(body))
	if err != nil {
		return 503
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	failure := http.StatusBadGateway
	if method == "POST" && (path == "/v1/payment_intents" || path == "/v2/Payment/Start") {
		failure = http.StatusGatewayTimeout
	}
	resp, err := gatewayHTTP.Do(req)
	if err != nil {
		return failure
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return http.StatusTooManyRequests
	}
	if resp.StatusCode >= 500 {
		return failure
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 502
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024+1))
	if err != nil || len(raw) > 1024*1024 || json.Unmarshal(raw, result) != nil {
		return failure
	}
	return 200
}
