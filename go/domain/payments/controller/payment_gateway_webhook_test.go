package controller

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	events "github.com/fssrepository/myscoutee-backend/go/domain/events/service"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	chat "github.com/fssrepository/myscoutee-base/server/go/domain/chat/controller"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type brokenPayload struct{}

func (brokenPayload) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestEventCheckoutRequests(t *testing.T) {
	a, _ := checkoutFixture(t)
	mux := http.NewServeMux()
	RegisterEventCheckout(mux, a, chat.ChatState{})
	for _, tc := range []struct {
		path, body string
		want       int
	}{
		{"/activities/events/checkout/pay", "{", 400}, {"/activities/events/checkout/pay", "{}", 400}, {"/activities/events/checkout/pay", `{"sourceId":"ev"}`, 200},
		{"/activities/events/join", "{", 400}, {"/activities/events/join", "{}", 400},
		{"/payment/webhooks/stripe", "{}", 401}, {"/payment/webhooks/stripe", strings.Repeat("x", (2<<20)+1), 413},
		{"/payment/webhooks/barion?PaymentId=bad", "", 400}, {"/payment/webhooks/barion?paymentId=other", "", 400}, {"/payment/webhooks/barion?paymentId=%zz", "", 400},
	} {
		checkResponse(t, mux, "POST", tc.path, tc.body, tc.want, "")
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/payment/webhooks/stripe", brokenPayload{}))
	if w.Code != 400 {
		t.Fatal(w.Code)
	}
}

func TestVerifiedWebhookFulfillment(t *testing.T) {
	p := bson.M{"_id": "p", "userId": "u", "sourceId": "ev", "checkoutSessionId": "s"}
	state := chat.ChatState{}
	a, _ := checkoutFixture(t, testdb.Failure())
	if code := finishWebhook(t.Context(), a.a, state, nil, 200); code != 200 {
		t.Fatal(code)
	}
	if code := finishWebhook(t.Context(), a.a, state, p, 200); code != 503 {
		t.Fatal(code)
	}
	a, _ = checkoutFixture(t, paymentRows(), paymentRows(p))
	if code := finishWebhook(t.Context(), a.a, state, p, 200); code != 200 {
		t.Fatal(code)
	}
	a, db := checkoutFixture(t)
	fallback := db.Respond
	db.Respond = func(cmd string, body bson.M) bson.D {
		switch body[cmd] {
		case "users":
			return paymentRows(a.p.User)
		case "payments":
			return paymentRows(p)
		case "events":
			return paymentRows(bson.M{"sourceId": "ev", "creatorUserId": "u"})
		case "accessPolicyDefinitions":
			return paymentRows(bson.M{"resourceType": "event", "permission": "join"})
		}
		return fallback(cmd, body)
	}
	if code := finishWebhook(t.Context(), a.a, state, p, 200); code != 200 {
		t.Fatal(code)
	}
	mux := http.NewServeMux()
	RegisterEventCheckout(mux, a, state)
	checkResponse(t, mux, "POST", "/activities/events/join", `{"sourceId":"ev"}`, 200, "unchanged")
}

func TestJoinPublicationFailures(t *testing.T) {
	fail, none := testdb.Failure(), paymentRows()
	for _, tc := range []struct {
		name, id string
		steps    []bson.D
		want     int
	}{
		{"counter", "ev", []bson.D{fail}, 503}, {"affinity", "ev", []bson.D{none, fail}, 503},
		{"sync", "ev", []bson.D{none, fail}, 503}, {"post", "ev", []bson.D{none, none, fail}, 503},
		{"notify", "", []bson.D{none, fail}, 503}, {"success", "ev", nil, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := checkoutFixture(t, tc.steps...)
			notice := &events.EventApproval{Event: bson.M{"sourceId": tc.id}}
			if tc.name == "notify" {
				notice.Recipients = []string{"host"}
			}
			joined := &events.JoinOutcome{Changed: []string{""}, Result: bson.M{"membershipStatus": "accepted"}, Notices: []*events.EventApproval{notice}}
			if tc.name == "affinity" {
				joined.Changed = []string{"ev"}
			}
			w := httptest.NewRecorder()
			writeJoin(w, httptest.NewRequest("POST", "/", nil), a.a, chat.ChatState{}, a.p.User, joined, nil)
			if w.Code != tc.want || tc.want == 200 && !strings.Contains(w.Body.String(), "accepted") {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}
