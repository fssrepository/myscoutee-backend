package service

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSimulatorAccessScopesAuthorizationToWorkspace(t *testing.T) {
	group := "workspace"
	users := testdb.Rows("users", bson.M{"userId": " alice "}, bson.M{}, bson.M{"userId": "bob"})
	payments := testdb.Rows("payments", bson.M{"checkoutSessionId": " one "}, bson.M{"checkoutSessionId": "one"}, bson.M{}, bson.M{"checkoutSessionId": "two"})
	for _, tc := range []struct {
		name      string
		workspace *string
		authorize bool
		replies   []bson.D
		status    int
	}{
		{"configuration", &group, false, nil, 200},
		{"dating", nil, true, []bson.D{users, payments}, 200},
		{"group", &group, true, []bson.D{users, payments}, 200},
		{"members unavailable", &group, true, []bson.D{testdb.Failure()}, 503},
		{"payments unavailable", &group, true, []bson.D{users, testdb.Failure()}, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := testdb.Offline(t, tc.replies...)
			calls := 0
			interceptSimulator(t, func(r *http.Request) string {
				calls++
				if r.Method != "POST" {
					t.Fatal("unexpected configuration request")
				}
				if tc.authorize {
					if r.URL.Path != "/myscoutee/v1/authorization-access" {
						t.Fatal("wrong authorization path")
					}
					var body struct {
						BaseGroupID                       string
						UserReferences, PaymentReferences []string
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Fatal(err)
					}
					want := "dating"
					if tc.workspace != nil {
						want = *tc.workspace
					}
					if body.BaseGroupID != want || !slices.Equal(body.UserReferences, []string{"alice", "bob"}) || !slices.Equal(body.PaymentReferences, []string{"myscoutee:one", "myscoutee:two"}) {
						t.Fatal("unscoped references", body)
					}
					workspace := f.Commands[0].Lookup("filter", "workspaceGroupId")
					if tc.workspace != nil && workspace.StringValue() != want || tc.workspace == nil && workspace.Type != bson.TypeNull {
						t.Fatal("unscoped member lookup")
					}
					ids := f.Commands[1].Lookup("filter", "userId", "$in").Array()
					if ids.Index(0).StringValue() != "alice" || ids.Index(1).StringValue() != "bob" {
						t.Fatal("unscoped payment lookup")
					}
				} else {
					var body map[string]any
					if r.URL.Path != "/myscoutee/v1/configuration-access" || json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 0 {
						t.Fatal("configuration request leaked payment data")
					}
				}
				return `{"url":"http://localhost/demo","expiresAt":"2028-08-01T04:00:00Z"}`
			})
			got, status := SimulatorAccess(t.Context(), f.DB, tc.workspace, tc.authorize)
			if status != tc.status || len(f.Commands) != len(tc.replies) || calls > 1 || (calls == 1) != (status == 200) {
				t.Fatal(status, len(f.Commands), calls)
			}
			if status == 200 && (got.URL != "http://localhost/demo" || got.ExpiresAt != "2028-08-01T04:00:00Z") {
				t.Fatal(got)
			}
		})
	}
}

func TestSimulatorAccessRejectsInvalidResponses(t *testing.T) {
	var response string
	interceptSimulator(t, func(*http.Request) string { return response })
	for _, response = range []string{"", `{"expiresAt":"later"}`, `{"url":"http://localhost"}`, strings.Repeat(" ", 65537) + "{}"} {
		if got, code := SimulatorAccess(t.Context(), nil, nil, false); code != 502 || got != (GatewayConfigurationAccess{}) {
			t.Fatal(code, got)
		}
	}
}

func TestSimulatorCredentialsAndEndpoints(t *testing.T) {
	interceptSimulator(t, func(*http.Request) string { t.Fatal("unexpected simulator call"); return "" })
	for header, want := range map[string]bool{"Bearer sk_test_local": true, " sk_test_local ": true, "Bearer different": false, "": false} {
		if SimulatorCallbackAuthorized(header) != want {
			t.Error("wrong callback decision")
		}
	}
	for _, part := range []string{"", ".", ".."} {
		if status := simulatorRequest(t.Context(), "GET", []string{"payment-methods", part}, nil, nil); status != 400 {
			t.Fatal(status)
		}
	}
	if code := simulatorRequest(t.Context(), "POST", nil, make(chan int), nil); code != 400 {
		t.Fatal(code)
	}
	for key, value := range map[string]string{
		"PAYMENT_SIMULATOR_API_KEY":                   "other",
		"PAYMENT_SIMULATOR_ENABLED":                   "false",
		"PAYMENT_SIMULATOR_BASE_URL":                  "https://external.example",
		"PAYMENT_SIMULATOR_REGISTRATION_CALLBACK_URL": "",
	} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			if _, status := gatewayConfiguration(t.Context()); status != 503 {
				t.Fatal(status)
			}
			if key == "PAYMENT_SIMULATOR_ENABLED" {
				if SimulatorCallbackAuthorized("Bearer sk_test_local") {
					t.Error("accepted disabled callback")
				}
				if provider, code := DemoProvider(t.Context()); provider != nil || code != 200 {
					t.Fatal(provider, code)
				}
			}
			if key == "PAYMENT_SIMULATOR_API_KEY" && SimulatorCallbackAuthorized("Bearer other") {
				t.Error("accepted a non-test credential")
			}
		})
	}
}

func TestPaymentProviderCatalogRequiresInstalledProcessors(t *testing.T) {
	barion := bson.M{"_id": "barion", "label": "Barion"}
	stripe := bson.M{"_id": "stripe", "label": "Stripe"}
	for _, tc := range []struct {
		name  string
		reply bson.D
		valid bool
	}{
		{"installed", testdb.Rows("paymentProviders", stripe, barion), true},
		{"missing", testdb.Rows("paymentProviders", barion), false},
		{"unknown", testdb.Rows("paymentProviders", barion, stripe, bson.M{"_id": "other", "label": "Other"}), false},
		{"incomplete", testdb.Rows("paymentProviders", stripe, bson.M{"_id": "barion"}), false},
		{"unavailable", testdb.Failure(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := testdb.Offline(t, tc.reply)
			got, err := AvailableProviders(t.Context(), f.DB)
			if (err == nil) != tc.valid || !tc.valid && got != nil {
				t.Fatal(got, err)
			}
			if !tc.valid {
				return
			}
			if len(got) != 2 || got[0]["id"] != "stripe" || got[1]["id"] != "barion" || !f.Commands[0].Lookup("filter", "enabled").Boolean() {
				t.Fatal(got)
			}
			sort := f.Commands[0].Lookup("sort").Document()
			if sort.Index(0).Key() != "sortOrder" || sort.Index(1).Key() != "label" || sort.Index(2).Key() != "_id" {
				t.Fatal("wrong catalog ordering")
			}
		})
	}
}
