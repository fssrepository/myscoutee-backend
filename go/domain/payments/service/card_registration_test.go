package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func cardCount(n int) bson.D { return testdb.Rows(cards, bson.M{"n": int64(n)}) }

func TestRegistrationTTL(t *testing.T) {
	for raw, want := range map[string]time.Duration{"PT3M": 3 * time.Minute, " 90S ": 90 * time.Second, "invalid": 10 * time.Minute, "-1m": 10 * time.Minute, "0s": 10 * time.Minute} {
		t.Setenv("PAYMENT_REGISTRATION_TTL", raw)
		if got := registrationTTL(); got != want {
			t.Errorf("%q gave %v", raw, got)
		}
	}
}

func TestBeginRegistrationDemo(t *testing.T) {
	noReg := testdb.Rows(registrations)
	existing := testdb.Rows(cards, bson.M{"_id": "pm", "status": "active", "expiryKey": 219912})
	full := testdb.Rows(registrations, pendingCardRegistration("stripe"))
	pending := `{"id":"gw","provider":"stripe","status":"pending","url":"https://shop.example/gw","verificationHold":{"amount":1,"currency":"EUR"}}`
	for _, tc := range []struct {
		name, config, replaces, response string
		replies                          []bson.D
		status                           int
	}{
		{"new", stripeDemoConfig, "", pending, []bson.D{noReg, cardCount(5), testdb.Written(1), testdb.Written(1)}, 200},
		{"replace", stripeDemoConfig, " pm ", pending, []bson.D{noReg, existing, testdb.Written(1), testdb.Written(1)}, 200},
		{"missing original", stripeDemoConfig, "pm", "", []bson.D{noReg, testdb.Rows(cards)}, 404},
		{"expired original", stripeDemoConfig, "pm", "", []bson.D{noReg, testdb.Rows(cards, bson.M{"status": "active", "expiryKey": 200001})}, 409},
		{"already deleted", stripeDemoConfig, "pm", "", []bson.D{noReg, testdb.Rows(cards, bson.M{"status": "deleted"})}, 409},
		{"failed lookup", stripeDemoConfig, "pm", "", []bson.D{noReg, testdb.Failure()}, 503},
		{"already pending", stripeDemoConfig, "", "", []bson.D{full}, 409},
		{"read unavailable", "", "", "", []bson.D{testdb.Failure()}, 503},
		{"changed provider", `{"provider":"barion","connected":true}`, "", "", []bson.D{noReg}, 400},
		{"disabled", `{"provider":"none","connected":true}`, "", "", []bson.D{noReg}, 503},
		{"disconnected", `{"provider":"stripe","connected":false}`, "", "", []bson.D{noReg}, 503},
		{"six saved", stripeDemoConfig, "", "", []bson.D{noReg, cardCount(6)}, 409},
		{"count failed", stripeDemoConfig, "", "", []bson.D{noReg, testdb.Failure()}, 503},
		{"insert failed", stripeDemoConfig, "", "", []bson.D{noReg, cardCount(0), testdb.Failure()}, 503},
		{"invalid start response", stripeDemoConfig, "", "{}", []bson.D{noReg, cardCount(0), testdb.Written(1), testdb.Written(1)}, 502},
		{"stale version", stripeDemoConfig, "", pending, []bson.D{noReg, cardCount(0), testdb.Written(1), testdb.Written(0)}, 409},
		{"write failure", stripeDemoConfig, "", pending, []bson.D{noReg, cardCount(0), testdb.Written(1), testdb.Failure()}, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := testdb.Offline(t, tc.replies...)
			var started string
			interceptSimulator(t, func(r *http.Request) string {
				switch r.URL.Path {
				case "/myscoutee/v1/configuration":
					return tc.config
				case "/myscoutee/v1/payment-method-registrations/gw":
					return pending
				case "/myscoutee/v1/payment-method-registrations":
					if r.Method != "POST" || len(f.Commands) != 3 || started != "" {
						t.Fatal("provider requested outside saved registration")
					}
					var body map[string]string
					if json.NewDecoder(r.Body).Decode(&body) != nil || body["provider"] != "stripe" || body["user_reference"] != "alice" || body["callback_url"] != "http://server/callback" || body["expires_at"] == "" {
						t.Fatal("invalid simulator payload")
					}
					started = body["registration_id"]
					if !strings.HasPrefix(started, "pmreg_") || f.Commands[2].Lookup("documents", "0", "_id").StringValue() != started {
						t.Fatal("registration id mismatch")
					}
					return tc.response
				}
				t.Fatal("unexpected simulator request")
				return ""
			})
			got, failure := BeginRegistration(t.Context(), f.DB, " alice ", true, " stripe ", tc.replaces, "")
			if len(f.Commands) != len(tc.replies) || (started != "") != (tc.response != "") {
				t.Fatalf("commands %d, started %v", len(f.Commands), started != "")
			}
			if tc.status != 200 {
				if failure == nil || failure.Status != tc.status || got != nil {
					t.Fatalf("failure %v", failure)
				}
				if tc.status == 400 && (failure.Code != "PAYMENT_PROVIDER_CHANGED" || failure.CurrentProvider == nil || *failure.CurrentProvider != "barion") {
					t.Fatal("missing replacement provider")
				}
				if tc.status == 502 && f.Commands[3].Lookup("updates", "0", "u", "status").StringValue() != "failed" {
					t.Fatal("pending registration left open")
				}
				return
			}
			if failure != nil || got["id"] != started || got["verificationHold"] == nil || *got["paymentUrl"].(*string) != "https://shop.example/gw" {
				t.Fatalf("provider result %v, %v", got, failure)
			}
			if text(got, "replacesPaymentMethodId") != strings.TrimSpace(tc.replaces) {
				t.Fatal("wrong original card")
			}
		})
	}
}

func TestOperatorRegistrationStartsWithHostedURL(t *testing.T) {
	for _, provider := range []string{"stripe", "barion"} {
		t.Run(provider, func(t *testing.T) {
			operator := testdb.Rows("deploymentConfigurations", operatorConfigurationRow(t, provider))
			catalog := testdb.Rows("paymentProviders", bson.M{"_id": "stripe", "label": "Stripe"}, bson.M{"_id": "barion", "label": "Barion"})
			first := []bson.D{testdb.Rows(registrations), operator, catalog}
			missing := testdb.Offline(t, append(first, testdb.Rows("deploymentConfigurations"))...)
			if _, failure := BeginRegistration(t.Context(), missing.DB, "alice", false, provider, "", ""); failure == nil || failure.Status != 503 {
				t.Fatal("missing operator key accepted")
			}
			f := testdb.Offline(t, append(first, operator, cardCount(0), testdb.Written(1), testdb.Written(1))...)
			calls := 0
			interceptCards(t, func(r *http.Request) string {
				calls++
				if len(f.Commands) != 6 || r.Method != "POST" {
					t.Fatal("provider called before insert")
				}
				if provider == "barion" {
					if r.URL.Host != "api.barion.com" || r.URL.Path != "/v2/Payment/Start" {
						t.Fatal(r.URL)
					}
					return barionHosted
				}
				if r.URL.Host != "api.stripe.com" || r.URL.Path != "/v1/checkout/sessions" {
					t.Fatal(r.URL)
				}
				return fmt.Sprintf(`{"id":"cs_setup","status":"open","url":"https://checkout.stripe.com/c/pay/cs_setup","expires_at":%d}`, time.Now().Add(time.Hour).Unix())
			})
			got, failure := BeginRegistration(t.Context(), f.DB, "alice", false, provider, "", "Save")
			if failure != nil || got["status"] != "pending" || calls != 1 || len(f.Commands) != 7 {
				t.Fatalf("start failure %v, calls %d, commands %d", failure, calls, len(f.Commands))
			}
			stored := f.Commands[6].Lookup("updates", "0", "u").Document()
			key := stored.Lookup("gatewayActionKey").StringValue()
			if key == "" || *got["paymentUrl"].(*string) != "https://shop.example/api/payment-methods/hosted?key="+key || stored.Lookup("gatewayRedirectUrl").StringValue() == "" {
				t.Fatal("hosted redirect missing")
			}
			if stored.Lookup("registrationReference").StringValue() == "" || (stored.Lookup("gatewayCancelKey").Type != 0) != (provider == "stripe") {
				t.Fatal("missing provider binding")
			}
			if (got["verificationHold"] != nil) != (provider == "barion") {
				t.Fatal("incorrect hold disclosure")
			}
			for _, k := range []string{"registrationReference", "gatewayRedirectUrl", "gatewayRegistrationId", "gatewayActionKey", "gatewayCancelKey"} {
				if _, leaked := got[k]; leaked {
					t.Error("exposed", k)
				}
			}
		})
	}
}

func TestCardRegistrationCallbackReloadsOwnerAndTrustsProviderState(t *testing.T) {
	t.Setenv("PAYMENT_SIMULATOR_ENABLED", "true")
	owner := testdb.Rows(registrations, bson.M{"userId": "alice"})
	pending := testdb.Rows(registrations, pendingCardRegistration("stripe"))
	empty := testdb.Rows(registrations)
	completed, waiting := "completed", "pending"
	for _, tc := range []struct {
		name, id     string
		callback     *string
		demo, cancel bool
		replies      []bson.D
		status       int
	}{
		{"blank", " ", nil, true, false, nil, 400},
		{"operator callback", "reg", &completed, false, false, nil, 400},
		{"nonterminal", "reg", &waiting, true, false, nil, 400},
		{"lookup error", "reg", &completed, true, false, []bson.D{testdb.Failure()}, 503},
		{"registration missing", "reg", &completed, true, false, []bson.D{empty}, 404},
		{"missing owner", "reg", &completed, true, false, []bson.D{testdb.Rows(registrations, bson.M{})}, 400},
		{"deleted after lookup", "reg", &completed, true, false, []bson.D{owner, empty}, 404},
		{"load error", "reg", &completed, true, false, []bson.D{owner, testdb.Failure()}, 503},
		{"cancel in simulator", "reg", nil, true, true, []bson.D{pending}, 400},
		{"forged completion", " reg ", &completed, true, false, []bson.D{owner, pending}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := testdb.Offline(t, tc.replies...)
			calls := 0
			interceptSimulator(t, func(r *http.Request) string {
				calls++
				if r.Method != "GET" || r.URL.Path != "/myscoutee/v1/payment-method-registrations/gw" {
					t.Fatal("unexpected provider request")
				}
				return `{"id":"gw","provider":"stripe","status":"pending"}`
			})
			got, status := CardRegistration(t.Context(), f.DB, "foreign", tc.id, tc.demo, tc.callback, tc.cancel)
			if status != tc.status || len(f.Commands) != len(tc.replies) {
				t.Fatal(status, len(f.Commands))
			}
			if status == 200 {
				if calls != 1 || got["status"] != "pending" || f.Commands[1].Lookup("filter", "userId").StringValue() != "alice" || f.Commands[1].Lookup("filter", "_id").StringValue() != "reg" {
					t.Fatal("unverified callback accepted")
				}
			} else if calls != 0 || got != nil {
				t.Fatal("unexpected provider call")
			}
		})
	}
}

func TestCardRegistrationFinishesOnlyAfterVerifiedHoldRelease(t *testing.T) {
	operator := testdb.Rows("deploymentConfigurations", operatorConfigurationRow(t, "barion"))
	authorized := fmt.Sprintf(`{"PaymentId":%q,"PaymentRequestId":"myscoutee:reg","PaymentType":"DelayedCapture","Status":"Authorized","Currency":"EUR","Total":1,"FundingSource":"BankCard","FundingInformation":{"ProcessResult":"Successful","BankCard":{"MaskedPan":"0425","BankCardType":"Visa","ValidThruMonth":"08","ValidThruYear":"2040"}}}`, barionPaymentID)
	released := fmt.Sprintf(`{"PaymentId":%q,"IsSuccessful":true}`, barionPaymentID)
	for _, tc := range []struct {
		name                      string
		consent, disclose, cancel bool
		reserve                   bson.D
		state, release            string
		follow                    []bson.D
		code                      int
		status                    string
	}{
		{"before consent", false, true, false, nil, "", "", nil, 200, "pending"},
		{"poll reserved", true, true, false, testdb.Written(0), "", "", nil, 200, "pending"},
		{"cancel throttled", true, true, true, testdb.Written(0), "", "", nil, 429, "pending"},
		{"reservation failed", true, true, false, testdb.Failure(), "", "", nil, 503, ""},
		{"undisclosed hold", true, false, false, testdb.Written(1), authorized, "", nil, 409, ""},
		{"release unavailable", true, true, false, testdb.Written(1), authorized, "{}", nil, 502, ""},
		{"no card details", true, true, false, testdb.Written(1), strings.Replace(authorized, "0425", "", 1), released, []bson.D{testdb.Written(1)}, 200, "failed"},
		{"cancel after authorization", true, true, true, testdb.Written(1), authorized, released, []bson.D{testdb.Written(1)}, 200, "failed"},
		{"success", true, true, false, testdb.Written(1), authorized, released, []bson.D{testdb.Rows(cards), testdb.Rows(cards), testdb.Written(1), testdb.Written(1)}, 200, "completed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := pendingCardRegistration("barion")
			reg["gatewayRegistrationId"] = barionPaymentID
			reg["gatewayActionKey"] = "action"
			reg["registrationReference"] = "private-token"
			if tc.consent {
				reg["consentedAtIso"] = "2026-07-12T10:00:00Z"
			}
			if tc.disclose {
				reg["verificationHold"] = bson.M{"amount": 1, "currency": "EUR"}
			}
			replies := []bson.D{testdb.Rows(registrations, reg)}
			if tc.reserve != nil {
				replies = append(replies, operator, tc.reserve)
			}
			replies = append(replies, tc.follow...)
			f := testdb.Offline(t, replies...)
			reads, cancels := 0, 0
			interceptCards(t, func(r *http.Request) string {
				if r.URL.Host != "api.barion.com" || len(f.Commands) != 3 {
					t.Fatal("card changed before verification finished")
				}
				switch r.URL.Path {
				case "/v4/payment/" + barionPaymentID + "/paymentstate":
					reads++
					if r.Method != "GET" || r.Header.Get("x-pos-key") != "operator-key" {
						t.Fatal("missing verification binding")
					}
					return tc.state
				case "/v2/Payment/CancelAuthorization":
					cancels++
					var request struct{ PaymentId string }
					if r.Method != "POST" || reads != 1 || json.NewDecoder(r.Body).Decode(&request) != nil || request.PaymentId != barionPaymentID {
						t.Fatal("wrong verification released")
					}
					return tc.release
				}
				t.Fatal("unexpected operation", r.URL.Path)
				return ""
			})
			got, code := CardRegistration(t.Context(), f.DB, " alice ", "reg", false, nil, tc.cancel)
			if code != tc.code || text(got, "status") != tc.status || len(f.Commands) != len(replies) {
				t.Fatalf("status %d/%s, %d commands", code, text(got, "status"), len(f.Commands))
			}
			if reads > 1 || cancels > 1 || (reads == 1) != (tc.state != "") || (cancels == 1) != (tc.release != "") {
				t.Fatal(reads, cancels)
			}
			if tc.status == "completed" {
				card := got["paymentMethod"].(bson.M)
				stored := f.Commands[5].Lookup("documents", "0").Document()
				if card["last4"] != "0425" || card["id"] != stored.Lookup("_id").StringValue() || stored.Lookup("providerPaymentMethodRef").StringValue() != "private-token" {
					t.Fatal("missing registered method")
				}
			}
			if tc.status == "completed" || tc.status == "failed" {
				assertTerminalRegistration(t, f.Commands[len(f.Commands)-1], got, tc.status)
			}
		})
	}
}

func assertTerminalRegistration(t *testing.T, cmd bson.Raw, got bson.M, status string) {
	t.Helper()
	update := cmd.Lookup("updates", "0").Document()
	filter, replacement := update.Lookup("q").Document(), update.Lookup("u").Document()
	if filter.Lookup("version").AsInt64() != 2 || filter.Lookup("userId").StringValue() != "alice" || replacement.Lookup("version").AsInt64() != 3 || replacement.Lookup("status").StringValue() != status {
		t.Fatal("lost registration version or owner")
	}
	for _, key := range []string{"verificationHold", "gatewayActionKey", "gatewayPaymentUrl", "gatewayRedirectUrl", "gatewayCancelKey", "registrationReference", "nextGatewayReadAt"} {
		if replacement.Lookup(key).Type != 0 || got[key] != nil {
			t.Error("terminal registration retained", key)
		}
	}
	raw, err := json.Marshal(got)
	if err != nil || got["paymentUrl"] != nil || strings.Contains(string(raw), "private-token") {
		t.Fatal("terminal response exposed provider data")
	}
}

func TestCardRegistrationStripeSetupAndRetry(t *testing.T) {
	reg := pendingCardRegistration("stripe")
	reg["gatewayRegistrationId"] = "cs_setup"
	reg["gatewayCancelKey"] = "cancel"
	reg["gatewayRedirectUrl"] = "https://checkout.stripe.com/c/pay/cs_setup"
	reg["gatewayActionKey"] = "action"
	reg["consentedAtIso"] = "2026-07-12T10:00:00Z"
	reg["replacesPaymentMethodId"] = "old"
	operator := testdb.Rows("deploymentConfigurations", operatorConfigurationRow(t, "stripe"))
	old := testdb.Rows(cards, bson.M{"_id": "old", "artworkKey": "graphite", "status": "active", "expiryKey": 219912})
	f := testdb.Offline(t, testdb.Rows(registrations, reg), operator, testdb.Rows(cards), old, testdb.Written(1), testdb.Written(1), testdb.Written(1))
	calls := 0
	interceptCards(t, func(r *http.Request) string {
		calls++
		if r.URL.Path != "/v1/checkout/sessions/cs_setup" || r.Method != "GET" || r.Header.Get("Authorization") != "Bearer operator-key" {
			t.Fatal("unexpected setup request")
		}
		return stripeCardResult
	})
	got, code := CardRegistration(t.Context(), f.DB, "alice", "reg", false, nil, false)
	if code != 200 || calls != 1 || len(f.Commands) != 7 {
		t.Fatal(code, calls, len(f.Commands))
	}
	assertTerminalRegistration(t, f.Commands[6], got, "completed")
	card := got["paymentMethod"].(bson.M)
	insert := f.Commands[4].Lookup("documents", "0").Document()
	if insert.Lookup("providerCustomerRef").StringValue() != "cus_owner" || insert.Lookup("providerPaymentMethodRef").StringValue() != "pm_secret" || insert.Lookup("replacesPaymentMethodId").StringValue() != "old" || insert.Lookup("artworkKey").StringValue() != "graphite" || card["last4"] != "4242" {
		t.Fatal("missing saved method details")
	}
	update := f.Commands[5].Lookup("updates", "0").Document()
	if update.Lookup("q", "_id").StringValue() != "old" || update.Lookup("q", "userId").StringValue() != "alice" || update.Lookup("q", "status").StringValue() != "active" || update.Lookup("u", "$set", "status").StringValue() != "replaced" || update.Lookup("u", "$set", "replacedByPaymentMethodId").StringValue() != card["id"] {
		t.Fatal("wrong method replaced")
	}
	var saved, completed bson.M
	if bson.Unmarshal(insert, &saved) != nil || bson.Unmarshal(f.Commands[6].Lookup("updates", "0", "u").Document(), &completed) != nil || completed["completedPaymentMethodId"] != card["id"] {
		t.Fatal("card not linked to registration")
	}
	for _, tc := range []struct {
		read    bson.D
		status  int
		present bool
	}{
		{testdb.Rows(cards, saved), 200, true}, {testdb.Rows(cards), 200, false}, {testdb.Failure(), 503, false},
	} {
		retry := testdb.Offline(t, testdb.Rows(registrations, completed), tc.read)
		out, status := CardRegistration(t.Context(), retry.DB, "alice", "reg", false, nil, false)
		if status != tc.status || calls != 1 || len(retry.Commands) != 2 {
			t.Fatal(status, calls, len(retry.Commands))
		}
		method, _ := out["paymentMethod"].(bson.M)
		if (method != nil) != tc.present || method != nil && (method["id"] != card["id"] || method["providerCustomerRef"] != nil || method["providerPaymentMethodRef"] != nil) {
			t.Fatal("unexpected repeated registration result")
		}
	}
}

func TestCardRegistrationGatewayReconciliation(t *testing.T) {
	const expired = "2001-01-01T00:00:00Z"
	const pending = `{"id":"gw","provider":"stripe","status":"pending"}`
	for _, tc := range []struct {
		name, initial, response string
		deadline                string
		missingID               bool
		follow                  []bson.D
		status                  int
		state                   string
	}{
		{"invalid deadline", "pending", "", "invalid", false, nil, 503, ""},
		{"missing gateway reference", "pending", "", "", true, nil, 503, ""},
		{"terminal", "cancelled", "", "", false, nil, 200, "cancelled"},
		{"wrong gateway", "pending", `{"id":"other","provider":"stripe"}`, "", false, nil, 502, ""},
		{"wrong provider", "pending", `{"id":"gw","provider":"barion"}`, "", false, nil, 502, ""},
		{"unavailable before deadline", "pending", "{}", "", false, nil, 502, ""},
		{"unavailable after deadline", "pending", "{}", expired, false, []bson.D{testdb.Written(1)}, 200, "expired"},
		{"padded provider status after deadline", "pending", `{"id":"gw","provider":"stripe","status":" PENDING "}`, expired, false, []bson.D{testdb.Written(1)}, 200, "expired"},
		{"provider pending after deadline", "pending", pending, expired, false, []bson.D{testdb.Written(1)}, 200, "expired"},
		{"provider cancelled", "pending", `{"id":"gw","provider":"stripe","status":"cancelled"}`, "", false, []bson.D{testdb.Written(1)}, 200, "cancelled"},
		{"unrecognized status", "pending", `{"id":"gw","provider":"stripe","status":"unexpected"}`, "", false, []bson.D{testdb.Written(1)}, 200, "failed"},
		{"empty token", "pending", `{"id":"gw","provider":"stripe","status":"completed"}`, "", false, []bson.D{testdb.Rows(cards)}, 400, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := pendingCardRegistration("stripe")
			reg["status"] = tc.initial
			if tc.deadline != "" {
				reg["expiresAtIso"] = tc.deadline
			}
			if tc.missingID {
				delete(reg, "gatewayRegistrationId")
			}

			calls := 0
			interceptSimulator(t, func(*http.Request) string { calls++; return tc.response })
			f := testdb.Offline(t, tc.follow...)
			out, code := refreshRegistration(t.Context(), f.DB, reg, true, false)
			if code != tc.status || text(out, "status") != tc.state || len(f.Commands) != len(tc.follow) || calls > 1 || (calls == 1) != (tc.response != "") {
				t.Fatal(code, text(out, "status"), len(f.Commands), calls)
			}
			if code == 200 && len(tc.follow) > 0 {
				assertTerminalRegistration(t, f.Commands[0], out, tc.state)
			}
		})
	}
}

func TestCompleteRegistrationValidatesDetailsAndPersistsOneCard(t *testing.T) {
	reg := pendingCardRegistration("stripe")
	gateway := gatewayRegistration{ProviderToken: " test-token ", Last4: "x42-42", ExpiryYear: 2040, ExpiryMonth: 1, CardholderName: "  Anna\t Doe\r\n" + strings.Repeat("x", 100)}
	none := testdb.Rows(cards)
	used := testdb.Rows(cards, bson.M{"artworkKey": "midnight"})
	f := testdb.Offline(t, none, used, testdb.Written(1))
	card, status := completeRegistration(t.Context(), f.DB, reg, gateway)
	if status != 200 || card["providerPaymentMethodRef"] != "test-token" || card["brand"] != "Card" || card["last4"] != "4242" || card["artworkKey"] != "emerald" || card["expiryKey"] != int32(204001) || card["cardholderName"] != "Anna Doe "+strings.Repeat("x", 55) {
		t.Fatalf("wrong normalized card, status %d", status)
	}
	for _, change := range []func(*gatewayRegistration){
		func(g *gatewayRegistration) { g.Last4 = "12" },
		func(g *gatewayRegistration) { g.ExpiryYear = 1999 },
		func(g *gatewayRegistration) { g.ExpiryYear = 2201 },
		func(g *gatewayRegistration) { g.ExpiryMonth = 0 },
		func(g *gatewayRegistration) { g.ExpiryMonth = 13 },
	} {
		bad := gateway
		change(&bad)
		db := testdb.Offline(t, none)
		if result, status := completeRegistration(t.Context(), db.DB, reg, bad); status != 502 || result != nil || len(db.Commands) != 1 {
			t.Fatal("invalid provider details saved")
		}
	}
	duplicate := testdb.DuplicateKey()
	same := testdb.Rows(cards, card)
	full := fullCardList()
	for _, tc := range []struct {
		name    string
		replies []bson.D
		code    int
	}{
		{"existing", []bson.D{same}, 200},
		{"initial read", []bson.D{testdb.Failure()}, 503},
		{"cannot read cards", []bson.D{none, testdb.Failure()}, 503},
		{"capacity reached", []bson.D{none, full}, 409},
		{"same registration", []bson.D{none, used, duplicate, same}, 200},
		{"unrelated conflict", []bson.D{none, used, duplicate, none}, 503},
		{"reload failed", []bson.D{none, used, duplicate, testdb.Failure()}, 503},
		{"insert failed", []bson.D{none, used, testdb.Failure()}, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.replies...)
			value, status := completeRegistration(t.Context(), db.DB, reg, gateway)
			if status != tc.code || len(db.Commands) != len(tc.replies) || status == 200 && value["_id"] != card["_id"] || status != 200 && value != nil {
				t.Fatal(status, len(db.Commands))
			}
		})
	}
}

func TestCompleteRegistrationResumesInterruptedReplacement(t *testing.T) {
	reg := pendingCardRegistration("stripe")
	reg["replacesPaymentMethodId"] = "old"
	gateway := gatewayRegistration{ProviderToken: "ref", Last4: "4242", ExpiryMonth: 1, ExpiryYear: 2040}
	old := testdb.Rows(cards, bson.M{"_id": "old", "status": "active", "expiryKey": 204001, "artworkKey": "coral"})
	f := testdb.Offline(t, testdb.Rows(cards), old, testdb.Written(1), testdb.Failure())
	if got, code := completeRegistration(t.Context(), f.DB, reg, gateway); code != 503 || got != nil || len(f.Commands) != 4 {
		t.Fatal("failed replacement reported as complete")
	}
	var inserted bson.M
	if err := bson.Unmarshal(f.Commands[2].Lookup("documents", "0").Document(), &inserted); err != nil {
		t.Fatal(err)
	}
	saved := testdb.Rows(cards, inserted)
	deleted := testdb.Rows(cards, bson.M{"_id": inserted["_id"], "status": "deleted", "replacesPaymentMethodId": "old"})

	replaced := func(by any) bson.D {
		return testdb.Rows(cards, bson.M{"_id": "old", "status": "replaced", "replacedByPaymentMethodId": by})
	}
	duplicate := testdb.DuplicateKey()
	for _, tc := range []struct {
		name    string
		replies []bson.D
		status  int
	}{
		{"new card was deleted", []bson.D{deleted}, 409},
		{"retry original write", []bson.D{saved, testdb.Written(1)}, 200},
		{"insert race", []bson.D{testdb.Rows(cards), old, duplicate, saved, testdb.Written(1)}, 200},
		{"already replaced by same card", []bson.D{saved, testdb.Written(0), replaced(inserted["_id"])}, 200},
		{"old card deleted", []bson.D{saved, testdb.Written(0), testdb.Rows(cards, bson.M{"status": "deleted"})}, 409},
		{"replaced by another card", []bson.D{saved, testdb.Written(0), replaced("different")}, 409},
		{"removed in parallel", []bson.D{saved, testdb.Written(0), testdb.Rows(cards)}, 409},
		{"cannot verify original", []bson.D{saved, testdb.Written(0), testdb.Failure()}, 503},
		{"original missing at start", []bson.D{testdb.Rows(cards), testdb.Rows(cards)}, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			retry := testdb.Offline(t, tc.replies...)
			result, code := completeRegistration(t.Context(), retry.DB, reg, gateway)
			if code != tc.status || len(retry.Commands) != len(tc.replies) || code == 200 && result["_id"] != inserted["_id"] || code != 200 && result != nil {
				t.Fatal(code, len(retry.Commands))
			}
			if retry.Commands[0].Lookup("filter", "registrationId").StringValue() != "reg" {
				t.Fatal("retry not scoped to registration")
			}
		})
	}
}
