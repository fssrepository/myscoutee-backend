package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func interceptSimulator(t *testing.T, fn cardTransport) {
	t.Helper()
	t.Setenv("PAYMENT_SIMULATOR_ENABLED", "true")
	t.Setenv("PAYMENT_SIMULATOR_API_KEY", "sk_test_local")
	t.Setenv("PAYMENT_SIMULATOR_BASE_URL", "http://payment-simulator:18082")
	t.Setenv("PAYMENT_SIMULATOR_REGISTRATION_CALLBACK_URL", "http://server/callback")
	previous := simulator
	t.Cleanup(func() { simulator = previous })
	simulator = &http.Client{Transport: cardTransport(func(req *http.Request) string {
		if req.URL.Host != "payment-simulator:18082" || req.Header.Get("Authorization") != "Bearer sk_test_local" {
			t.Fatal("wrong simulator target or credential")
		}
		return fn(req)
	})}
}

const stripeDemoConfig = `{"provider":"stripe","connected":true}`

func TestSavedCardOperationsRequireOwner(t *testing.T) {
	t.Setenv("PAYMENT_ENABLE_PAY", "true")
	f := testdb.Offline(t)
	ctx := t.Context()
	if value, status := SavedCards(ctx, f.DB, " ", false, 0, 6); status != 400 || value != nil {
		t.Errorf("list status %d", status)
	}
	if value, status := CardRegistration(ctx, f.DB, " ", "reg", false, nil, false); status != 400 || value != nil {
		t.Errorf("registration status %d", status)
	}
	if status := DeleteCard(ctx, f.DB, " ", "card", false); status != 400 {
		t.Errorf("delete status %d", status)
	}
	if value, failure := BeginRegistration(ctx, f.DB, " ", false, "stripe", "", ""); failure == nil || failure.Status != 400 || value != nil {
		t.Errorf("start failure %v", failure)
	}
	if len(f.Commands) != 0 {
		t.Errorf("%d commands without owner", len(f.Commands))
	}
}

func TestSavedCardsRankFilterAndPageForOwner(t *testing.T) {
	interceptSimulator(t, func(r *http.Request) string {
		if r.Method != "GET" || r.URL.Path != "/myscoutee/v1/configuration" {
			t.Fatal("unexpected simulator request")
		}
		return stripeDemoConfig
	})
	card := func(id, provider, status, at string, expiry int) bson.M {
		return bson.M{"_id": id, "status": status, "provider": provider, "expiryKey": expiry, "createdAtIso": at, "artworkKey": "coral", "providerCustomerRef": "private", "providerPaymentMethodRef": "private"}
	}
	rows := testdb.Rows(cards, card("past", "stripe", "active", "2026", 200001), card("reconnect", "barion", "active", "2025", 219901), card("b", "stripe", "active", "2025", 219901), card("expired", "stripe", "expired", "2025", 219901), card("a", "stripe", "active", "2025", 219901), card("new", "stripe", "active", "2026", 219901))
	for _, tc := range []struct {
		page, size int
		ids        []string
		next       string
	}{
		{-1, 2, []string{"new", "a"}, "1"},
		{1, 2, []string{"b", "reconnect"}, "2"},
		{2, 2, []string{"past", "expired"}, ""},
		{0, 0, []string{"new"}, "1"},
		{0, 200, []string{"new", "a", "b", "reconnect", "past", "expired"}, ""},
		{int(^uint(0) >> 1), 6, nil, ""},
	} {
		f := testdb.Offline(t, testdb.Rows(registrations), rows)
		got, code := SavedCards(t.Context(), f.DB, " alice ", true, tc.page, tc.size)
		if code != 200 || got["total"] != 6 || got["canAdd"] != true || *got["currentProvider"].(*string) != "stripe" {
			t.Fatalf("page %d status %d, result %v", tc.page, code, got)
		}
		for _, cmd := range f.Commands {
			if cmd.Lookup("filter", "userId").StringValue() != "alice" {
				t.Fatal("wrong owner")
			}
		}
		for _, key := range []string{"providerCustomerRef", "providerPaymentMethodRef"} {
			if f.Commands[1].Lookup("projection", key).AsInt64() != 0 {
				t.Fatal("unprojected", key)
			}
		}
		var ids []string
		for _, item := range got["items"].([]bson.M) {
			ids = append(ids, text(item, "id"))
			if item["providerPaymentMethodRef"] != nil || item["providerCustomerRef"] != nil || item["artworkUrl"] != "/media/public?key=payment-cards/card-coral.webp" {
				t.Fatal("unexpected card data")
			}
		}
		next := got["nextCursor"].(*string)
		if !slices.Equal(ids, tc.ids) || (next == nil) != (tc.next == "") || next != nil && *next != tc.next {
			t.Errorf("page %d ids %v cursor %v", tc.page, ids, next)
		}
	}
}

func TestDeleteCardOnlyRevokesEligibleSimulatorCards(t *testing.T) {
	for _, tc := range []struct {
		name, state  string
		demo, revoke bool
		replies      []bson.D
		status       int
	}{
		{"active", "active", true, true, []bson.D{testdb.Written(1)}, 204},
		{"expired", "expired", true, true, []bson.D{testdb.Written(1)}, 204},
		{"local only", "active", false, false, []bson.D{testdb.Written(1)}, 204},
		{"concurrent deletion", "active", false, false, []bson.D{testdb.Written(0)}, 409},
		{"cannot persist", "active", false, false, []bson.D{testdb.Failure()}, 503},
		{"already replaced", "replaced", true, false, nil, 409},
		{"missing", "", true, false, nil, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			interceptSimulator(t, func(r *http.Request) string {
				calls++
				if r.Method != "DELETE" || r.URL.Path != "/myscoutee/v1/payment-methods/barion/test-token" {
					t.Fatal("unexpected revoke")
				}
				return "{}"
			})
			read := testdb.Rows(cards)
			if tc.state != "" {
				read = testdb.Rows(cards, bson.M{"_id": "pm", "status": tc.state, "provider": "barion", "providerPaymentMethodRef": "test-token"})
			}
			f := testdb.Offline(t, append([]bson.D{read}, tc.replies...)...)
			status := DeleteCard(t.Context(), f.DB, " alice ", " pm ", tc.demo)
			if status != tc.status || (calls == 1) != tc.revoke || len(f.Commands) != 1+len(tc.replies) {
				t.Fatal(status, calls, len(f.Commands))
			}
			q := f.Commands[0].Lookup("filter")
			if q.Document().Lookup("userId").StringValue() != "alice" || q.Document().Lookup("_id").StringValue() != "pm" {
				t.Fatal("wrong card owner")
			}
			if len(tc.replies) > 0 {
				w := f.Commands[1].Lookup("updates", "0").Document()
				if w.Lookup("q", "userId").StringValue() != "alice" || w.Lookup("u", "$set", "status").StringValue() != "deleted" || w.Lookup("u", "$inc", "version").AsInt64() != 1 {
					t.Fatal("unexpected deletion")
				}
			}
		})
	}
	t.Run("provider cleanup unavailable", func(t *testing.T) {
		t.Setenv("PAYMENT_SIMULATOR_ENABLED", "true")
		t.Setenv("PAYMENT_SIMULATOR_BASE_URL", "")
		f := testdb.Offline(t, testdb.Rows(cards, bson.M{"_id": "pm", "status": "active", "provider": "stripe", "providerPaymentMethodRef": "token"}), testdb.Written(1))
		if status := DeleteCard(t.Context(), f.DB, "alice", "pm", true); status != 204 {
			t.Fatal(status)
		}
	})
}

func TestCardsAvailableRequiresConfiguredProviderAndCatalog(t *testing.T) {
	cfg := func(id string) bson.D {
		return testdb.Rows("deploymentConfigurations", bson.M{"payment": bson.M{"providerId": id}})
	}
	stripe, barion := bson.M{"_id": "stripe"}, bson.M{"_id": "barion"}
	for _, tc := range []struct {
		name            string
		replies         []bson.D
		enabled, failed bool
	}{
		{"absent", []bson.D{testdb.Rows("deploymentConfigurations")}, false, false},
		{"configuration read error", []bson.D{testdb.Failure()}, false, true},
		{"unknown", []bson.D{cfg("other")}, false, false},
		{"catalog read error", []bson.D{cfg("stripe"), testdb.Failure()}, false, true},
		{"incomplete", []bson.D{cfg("barion"), testdb.Rows("paymentProviders", barion)}, false, false},
		{"unregistered", []bson.D{cfg("stripe"), testdb.Rows("paymentProviders", stripe, bson.M{"_id": "unknown"})}, false, false},
		{"enabled", []bson.D{cfg(" BARION "), testdb.Rows("paymentProviders", stripe, barion)}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := testdb.Offline(t, tc.replies...)
			if enabled, err := CardsAvailable(t.Context(), f.DB, false); enabled != tc.enabled || (err != nil) != tc.failed || len(f.Commands) != len(tc.replies) {
				t.Fatal(enabled, err)
			}
		})
	}
	for _, id := range []string{"stripe", "barion", "none", "unknown"} {
		t.Run(id, func(t *testing.T) {
			interceptSimulator(t, func(*http.Request) string { return fmt.Sprintf(`{"provider":%q,"connected":true}`, id) })
			if ok, err := CardsAvailable(t.Context(), nil, true); ok != (id == "stripe" || id == "barion") || err != nil {
				t.Fatal(ok, err)
			}
		})
	}
}

func pendingCardRegistration(provider string) bson.M {
	return bson.M{"_id": "reg", "userId": "alice", "version": int64(2), "provider": provider, "status": "pending", "gatewayRegistrationId": "gw", "gatewayPaymentUrl": "https://shop.example/continue", "expiresAtIso": time.Now().UTC().Add(time.Hour).Format(time.RFC3339)}
}

func fullCardList() bson.D {
	rows := make([]bson.M, 0, len(artworkKeys))
	for _, key := range artworkKeys {
		rows = append(rows, bson.M{"status": "active", "artworkKey": key})
	}
	return testdb.Rows(cards, rows...)
}

func TestSavedCardsReadinessAndPendingState(t *testing.T) {
	noReg, noCards := testdb.Rows(registrations), testdb.Rows(cards)
	cfg := testdb.Rows("deploymentConfigurations", operatorConfigurationRow(t, "stripe"))
	reg := pendingCardRegistration("stripe")
	reg["verificationHold"] = bson.M{"amount": 1, "currency": "EUR"}
	reg["gatewayActionKey"] = "private"
	pending := testdb.Rows(registrations, reg)
	full := fullCardList()
	for _, tc := range []struct {
		name, config        string
		demo                bool
		replies             []bson.D
		status              int
		canAdd, showPending bool
	}{
		{"ready", "", false, []bson.D{noReg, cfg, cfg, noCards}, 200, true, false},
		{"credentials removed", "", false, []bson.D{noReg, cfg, testdb.Rows("deploymentConfigurations"), noCards}, 200, false, false},
		{"no deployment", "", false, []bson.D{noReg, testdb.Rows("deploymentConfigurations"), noCards}, 200, false, false},
		{"registration read failed", "", false, []bson.D{testdb.Failure()}, 503, false, false},
		{"provider read failed", "", false, []bson.D{noReg, testdb.Failure()}, 503, false, false},
		{"cards read failed", "", false, []bson.D{noReg, cfg, cfg, testdb.Failure()}, 503, false, false},
		{"still pending", "", false, []bson.D{pending, cfg, noCards}, 200, false, true},
		{"six cards", stripeDemoConfig, true, []bson.D{noReg, full}, 200, false, false},
		{"disconnected", `{"provider":"barion","connected":false}`, true, []bson.D{noReg, noCards}, 200, false, false},
		{"none", `{"provider":"none","connected":true}`, true, []bson.D{noReg, noCards}, 200, false, false},
		{"unsupported", `{"provider":"other","connected":true}`, true, []bson.D{noReg, noCards}, 200, false, false},
		{"unavailable", "", true, []bson.D{noReg, noCards}, 200, false, false},
		{"cannot refresh", stripeDemoConfig, true, []bson.D{pending, noCards}, 200, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			interceptCards(t, func(*http.Request) string { t.Fatal("cards page polled a live provider"); return "" })
			interceptSimulator(t, func(r *http.Request) string {
				if !tc.demo {
					t.Fatal("operator mode contacted simulator")
				}
				if strings.HasSuffix(r.URL.Path, "/configuration") {
					return tc.config
				}
				return ""
			})
			f := testdb.Offline(t, tc.replies...)
			got, status := SavedCards(t.Context(), f.DB, "alice", tc.demo, 0, 6)
			if status != tc.status || len(f.Commands) != len(tc.replies) {
				t.Fatal(status, len(f.Commands))
			}
			if status != 200 {
				if got != nil {
					t.Fatal("failed read returned cards")
				}
				return
			}
			row := got["pendingRegistration"].(bson.M)
			if got["canAdd"] != tc.canAdd || (row != nil) != tc.showPending {
				t.Fatalf("canAdd %v, pending %v", got["canAdd"], row != nil)
			}
			if row != nil {
				raw, _ := json.Marshal(row)
				if row["verificationHold"] == nil || *row["paymentUrl"].(*string) != reg["gatewayPaymentUrl"] || strings.Contains(string(raw), "private") {
					t.Fatal("incorrect pending disclosure")
				}
			}
		})
	}
}

func TestSavedCardsReconcileExpiredRegistrationBeforeOfferingAnother(t *testing.T) {
	operator := testdb.Rows("deploymentConfigurations", operatorConfigurationRow(t, "stripe"))
	interceptCards(t, func(*http.Request) string { t.Fatal("missing provider registration should not be queried"); return "" })
	for _, tc := range []struct {
		name, deadline string
		write          bson.D
		available      bool
	}{
		{"expired", "2001-01-01T00:00:00Z", testdb.Written(1), true},
		{"update lost", "2001-01-01T00:00:00Z", testdb.Written(0), false},
		{"malformed deadline", "invalid", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := pendingCardRegistration("stripe")
			reg["expiresAtIso"] = tc.deadline
			delete(reg, "gatewayRegistrationId")
			replies := []bson.D{testdb.Rows(registrations, reg)}
			if tc.write != nil {
				replies = append(replies, operator, tc.write)
			}
			replies = append(replies, operator)
			if tc.available {
				replies = append(replies, operator)
			}
			replies = append(replies, testdb.Rows(cards))
			f := testdb.Offline(t, replies...)
			result, status := SavedCards(t.Context(), f.DB, "alice", false, 0, 6)
			if status != 200 || len(f.Commands) != len(replies) || result["canAdd"] != tc.available || (result["pendingRegistration"].(bson.M) == nil) != tc.available {
				t.Fatal(status, len(f.Commands), result["canAdd"])
			}
		})
	}
}

func TestSavedCardsUnavailableForNewRegistrations(t *testing.T) {
	t.Setenv("PAYMENT_SIMULATOR_ENABLED", "false")
	t.Setenv("PAYMENT_ENABLE_PAY", "false")
	noReg := testdb.Rows(registrations)
	noConfig := testdb.Rows("deploymentConfigurations")
	cfg := testdb.Rows("deploymentConfigurations", bson.M{"payment": bson.M{"providerId": "stripe"}})
	existing := testdb.Rows(cards, bson.M{"_id": "pm", "status": "active", "expiryKey": 219912, "provider": "barion"}, bson.M{"_id": "pm2", "status": "active", "expiryKey": 219912, "provider": "stripe"})
	for _, tc := range []struct {
		demo    bool
		replies []bson.D
	}{
		{true, []bson.D{noReg, existing}}, {false, []bson.D{noReg, cfg, existing}},
	} {
		f := testdb.Offline(t, tc.replies...)
		got, code := SavedCards(t.Context(), f.DB, "alice", tc.demo, 0, 6)
		if code != 200 || got["canAdd"] != false || got["total"] != 2 || len(f.Commands) != len(tc.replies) {
			t.Fatal(code, len(f.Commands))
		}
	}
	f := testdb.Offline(t, noConfig)
	if ok, err := CardsAvailable(t.Context(), f.DB, true); err != nil || ok {
		t.Fatal(ok, err)
	}
	if code := DeleteCard(t.Context(), f.DB, "alice", " ", false); code != 400 || len(f.Commands) != 1 {
		t.Fatal(code)
	}
	if _, code := refreshRegistration(t.Context(), f.DB, pendingCardRegistration("stripe"), true, false); code != 503 {
		t.Fatal(code)
	}
}

func TestCardRegistrationRejectsCompletionWithoutConsent(t *testing.T) {
	operator := testdb.Rows("deploymentConfigurations", operatorConfigurationRow(t, "stripe"))
	for _, cancel := range []bool{false, true} {
		reg := pendingCardRegistration("stripe")
		reg["gatewayActionKey"] = "action"
		reg["gatewayRegistrationId"] = "cs_setup"
		if !cancel {
			reg["expiresAtIso"] = "2001-01-01T00:00:00Z"
		}
		f := testdb.Offline(t, testdb.Rows(registrations, reg), operator, testdb.Written(1))
		interceptCards(t, func(*http.Request) string { return stripeCardResult })
		got, status := CardRegistration(t.Context(), f.DB, "alice", "reg", false, nil, cancel)
		if status != 200 || len(f.Commands) != 3 || got["status"] != "failed" {
			t.Fatal(status, len(f.Commands))
		}
		assertTerminalRegistration(t, f.Commands[2], got, "failed")
	}
}
