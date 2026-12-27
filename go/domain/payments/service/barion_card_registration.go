package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/fssrepository/myscoutee-base/server/go/common/util"
)

// The amount shown by the hosted page and the amount submitted to the
// gateway come from the same authorization. Never capture this verification.
const verificationEUR = 1

// More frequent reads start another five-second throttle window.
func (barionProcessor) pollInterval() time.Duration { return 6 * time.Second }

func (g barionProcessor) startRegistration(ctx context.Context, r registrationRequest) (gatewayRegistration, int) {
	minutes := min(60, max(1, int(time.Until(r.Deadline).Round(time.Minute)/time.Minute)))
	name := util.FirstNonBlank(r.Title, "MyScoutee")
	id := "myscoutee:" + r.ID
	item := map[string]any{"Name": name, "Description": name, "Quantity": 1, "Unit": "pcs", "UnitPrice": verificationEUR, "ItemTotal": verificationEUR}
	payload := map[string]any{"PaymentType": "DelayedCapture", "DelayedCapturePeriod": "0.00:01:00",
		"PaymentWindow": fmt.Sprintf("0.%02d:%02d:00", minutes/60, minutes%60),
		"GuestCheckOut": true, "FundingSources": []string{"BankCard"}, "PaymentRequestId": id, "Locale": "en-US", "Currency": "EUR",
		"InitiateRecurrence": true, "RecurrenceId": r.Reference, "RecurrenceType": "OneClickPayment",
		"Transactions": []map[string]any{{"POSTransactionId": id + ":0", "Payee": g.merchant, "Total": verificationEUR, "Items": []any{item}}},
		"RedirectUrl":  g.publicURL + "/game?payment=success", "CallbackUrl": g.publicURL + "/api/payment/webhooks/barion"}
	resp, code := g.barionPost(ctx, "Start", payload, "")
	if code != 200 {
		return gatewayRegistration{}, code
	}
	paymentID := barionGUID(resp.PaymentID)
	if !validHostedURL(g.hostedOrigin(), resp.GatewayURL) || paymentID == "" ||
		resp.PaymentRequestID != "" && resp.PaymentRequestID != id || !strings.EqualFold(resp.Status, "Prepared") {
		return gatewayRegistration{}, 502
	}
	return gatewayRegistration{PublicURL: g.publicURL, ID: paymentID, Provider: g.provider, URL: resp.GatewayURL, Status: "pending",
		ExpiresAt: util.ISO(time.Now().Add(time.Duration(minutes) * time.Minute)),
		Hold:      &verificationHold{Amount: verificationEUR, Currency: "EUR"}}, 200
}

func (g barionProcessor) registration(ctx context.Context, r registrationRequest, cancel bool) (gatewayRegistration, int) {
	state, code := g.barionState(ctx, r.GatewayID)
	if code != 200 {
		return gatewayRegistration{}, code
	}
	result := gatewayRegistration{ID: r.GatewayID, Provider: g.provider, Status: "pending"}
	if state.PaymentRequestID != "myscoutee:"+r.ID || state.PaymentType != "DelayedCapture" || state.Currency != "EUR" {
		return gatewayRegistration{}, 409
	}
	status := state.authorization(r.GatewayID).Status
	switch status {
	case "expired":
		result.Status = "expired"
	case "failed":
		result.Status = "cancelled"
	case "authorized", "released":
		amount, err := state.Total.Float64()
		if err != nil || amount != verificationEUR && !(status == "released" && amount == 0) {
			return gatewayRegistration{}, 409
		}
		result.Status = "authorized"
		if status == "released" {
			result.Status = "completed"
		}
		card := state.FundingInformation.BankCard
		if !cancel && state.FundingSource == "BankCard" && len(card.MaskedPan) == 4 && (state.RecurrenceResult == "" || state.RecurrenceResult == "Successful") && state.FundingInformation.ProcessResult == "Successful" {
			result.Last4, result.Brand, result.ProviderToken = card.MaskedPan, card.BankCardType, r.Reference
			result.ExpiryMonth, _ = strconv.Atoi(card.ValidThruMonth)
			result.ExpiryYear, _ = strconv.Atoi(card.ValidThruYear)
		}
	case "captured":
		return gatewayRegistration{}, 409
	}
	return result, 200
}

func (g barionProcessor) releaseVerification(ctx context.Context, id string) int {
	resp, code := g.barionPost(ctx, "CancelAuthorization", map[string]any{"PaymentId": id}, "")
	if code != 200 {
		return code
	}
	if !resp.IsSuccessful || barionGUID(resp.PaymentID) != id {
		return 502
	}
	return 200
}

func (g barionProcessor) completeChallenge(ctx context.Context, id string) int {
	if !barionID.MatchString(id) {
		return 409
	}
	resp, code := g.barionPost(ctx, "Complete", map[string]any{"PaymentId": id}, "")
	if code != 200 || barionGUID(resp.PaymentID) != id || !resp.IsSuccessful {
		return 502
	}
	return 200
}
