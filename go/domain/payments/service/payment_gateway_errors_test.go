package service

import (
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type paymentResponse func(*http.Request) (*http.Response, error)

func (f paymentResponse) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type paymentReadFailure struct{}

func (paymentReadFailure) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestGatewayIOErrors(t *testing.T) {
	ctx := t.Context()
	g := paymentGateway{endpoint: "https://gateway.test"}
	previous := gatewayHTTP
	t.Cleanup(func() { gatewayHTTP = previous })
	interceptSimulator(t, func(*http.Request) string { t.Fatal("unexpected simulator call"); return "" })
	for _, tc := range []struct {
		status int
		body   string
		want   int
	}{
		{0, "", 504}, {101, "", 502}, {400, "", 502}, {429, "", 429}, {500, "", 504}, {200, "read error", 504}, {200, strings.Repeat("x", 1048577), 504},
	} {
		gatewayHTTP = &http.Client{Transport: paymentResponse(func(r *http.Request) (*http.Response, error) {
			if tc.status == 0 {
				return nil, errors.New("offline")
			}
			var reader io.Reader = strings.NewReader(tc.body)
			if tc.body == "read error" {
				reader = paymentReadFailure{}
			}
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(reader)}, nil
		})}
		simulator = gatewayHTTP
		if code := g.request(ctx, "POST", "/v1/payment_intents", "", nil, &bson.M{}); code != tc.want {
			t.Fatal(tc.status, code)
		}
		if code := simulatorRequest(ctx, "GET", nil, nil, &bson.M{}); code != 502 {
			t.Fatal(tc.status, code)
		}
	}
	if code := g.request(ctx, "bad method", "/", "", nil, nil); code != 503 {
		t.Fatal(code)
	}
	if code := simulatorRequest(ctx, "bad method", nil, nil, nil); code != 503 {
		t.Fatal(code)
	}
	if _, code := (simulatorRegistrar{}).registration(ctx, registrationRequest{}, true); code != 400 {
		t.Fatal(code)
	}
	if _, code := DemoProvider(ctx); code != 502 {
		t.Fatal(code)
	}
}

func TestSimulatorAndProviderSettings(t *testing.T) {
	for _, raw := range []string{"%", "https://u@localhost", "http://localhost?q", "http://localhost?", "http://localhost#abc", "file://localhost"} {
		if simulatorEndpoint(raw) != "" {
			t.Fatal(raw)
		}
	}
	if simulatorEndpoint("https://localhost/") != "https://localhost" {
		t.Fatal("https")
	}
	var response string
	interceptSimulator(t, func(*http.Request) string { return response })
	response = "{}"
	if _, code := DemoProvider(t.Context()); code != 502 {
		t.Fatal(code)
	}
	response = `{"provider":"stripe","connected":false}`
	if id, code := DemoProvider(t.Context()); code != 200 || id != nil {
		t.Fatal(id, code)
	}
	response = `{"provider":"stripe","connected":true}`
	if id, code := DemoProvider(t.Context()); code != 200 || id != "stripe" {
		t.Fatal(id, code)
	}
	ctx := t.Context()
	if _, code := resolveGateway(ctx, testdb.Offline(t, testdb.Failure()).DB, false, "stripe", false); code != 503 {
		t.Fatal(code)
	}
	t.Setenv("PAYMENT_STRIPE_API_KEY", "test")
	if _, code := resolveGateway(ctx, testdb.Offline(t, payRows(bson.M{"payment": bson.M{"providerId": "stripe"}})).DB, false, "stripe", false); code != 200 {
		t.Fatal(code)
	}
	t.Setenv("PAYMENT_BARION_TEST_GATEWAY_ENABLED", "true")
	t.Setenv("PAYMENT_BARION_API_BASE_URL", "http://payment-simulator")
	t.Setenv("PAYMENT_SIMULATOR_BARION_MERCHANT_ACCOUNT", "")
	response = `{"provider":"barion","connected":true,"credential":"test"}`
	for _, public := range []string{"", "https://shop.test"} {
		t.Setenv("PAYMENT_SIMULATOR_APPLICATION_BASE_URL", public)
		if _, code := resolveGateway(ctx, nil, true, "barion", true); code != 503 {
			t.Fatal(code)
		}
	}
}

func TestProviderValidationAndCursorErrors(t *testing.T) {
	for _, logo := range []string{"%", "assets/" + strings.Repeat("a", 2048), "assets/a\u0085b", "https:///a", "//example.test/a", "other/a"} {
		if _, err := paymentProvider(bson.M{"_id": "stripe", "label": "Test", "logoUrl": logo}); err == nil {
			t.Fatal(logo)
		}
	}
	if _, err := paymentProvider(bson.M{"_id": "stripe", "label": "Test", "logoAlt": "a\nb"}); err == nil {
		t.Fatal("control character")
	}
	registry := bson.NewRegistry()
	registry.RegisterTypeDecoder(reflect.TypeFor[bson.M](), bson.ValueDecoderFunc(func(bson.DecodeContext, bson.ValueReader, reflect.Value) error { return errors.New("bad provider") }))
	db := testdb.Offline(t, payRows(bson.M{})).DB.Client().Database("test", options.Database().SetRegistry(registry))
	if _, err := AvailableProviders(t.Context(), db); err == nil {
		t.Fatal("bad provider")
	}
	pending := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(7), "ns": "test.paymentProviders", "firstBatch": bson.A{}}}}
	if _, err := AvailableProviders(t.Context(), testdb.Offline(t, pending, testdb.Failure(), testdb.Written(1)).DB); err == nil {
		t.Fatal("broken cursor")
	}
}

func TestRefundPreviewBoundaries(t *testing.T) {
	now := paymentTime("2026-03-07T10:00")
	if now == nil || now.Hour() != 10 {
		t.Fatal(now)
	}
	rules := []shared.PricingCancellationRule{{OffsetUnit: new("weeks"), OffsetValue: new(int32(1))}, {}}
	if r := refundRule(rules, now.AddDate(0, 0, 7), *now); r != &rules[0] {
		t.Fatal(r)
	}
	row := bson.M{"fulfillmentKind": "cash-receipt", "amount": 10.0, "refundedAmount": 2.0}
	if p := paymentRefundPreview(row, nil, *now, true); p.Status != "full" || p.RefundableAmount != 8 {
		t.Fatal(p)
	}
	row["status"] = "deleted"
	if p := paymentRefundPreview(row, nil, *now, false); p.Status != "not_eligible" || p.RefundableAmount != 0 {
		t.Fatal(p)
	}
	for _, enabled := range []*bool{nil, new(false), new(true)} {
		if p := paymentRefundPreview(bson.M{"amount": 3.0}, &shared.PricingCancellationPolicy{Enabled: enabled}, time.Time{}, false); !p.noPolicy {
			t.Fatal(p)
		}
	}
}
