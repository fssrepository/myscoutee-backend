package transport

import (
	"encoding/json"
	"github.com/fssrepository/myscoutee-backend/go/internal/testhttp"
	"net/http"

	"strings"
	"testing"
	"time"

	support "github.com/fssrepository/myscoutee-base/server/go/common/transport"
)

func TestPaymentWakeupSendsOnlyActiveScopeAndRequiresReceipt(t *testing.T) {
	group := "fixture"
	handler := testhttp.Handler(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Method != "POST" || r.Header.Get(support.ModeHeader) != "DEMO" || json.NewDecoder(r.Body).Decode(&body) != nil {
			w.WriteHeader(400)
			return
		}
		scope, ok := body["scope"].(map[string]any)
		if !ok || scope["active"] != true || scope["groupId"] != group {
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case checkoutRoot + "cancellations":
			if len(body) != 1 {
				w.WriteHeader(400)
				return
			}
			w.Write([]byte(`{"completed":true}`))
		case checkoutRoot + "expire":
			if body["eventId"] != "event" || body["userId"] != "user" {
				w.WriteHeader(400)
				return
			}
			json.NewEncoder(w).Encode(support.Receipt{Completed: body["nowIso"] == "now"})
		default:
			w.WriteHeader(404)
		}
	})
	client, err := support.NewClient("https://service.test", strings.Repeat("x", 43), true, time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	client = client.WithTransport(handler)
	defer client.Close()
	for _, tc := range []struct {
		id, uid, now string
		ok           bool
	}{{"", "", "", true}, {"event", "user", "now", true}, {"event", "user", "later", false}} {
		err := SendMembership(t.Context(), client.For(true), &group, tc.id, tc.uid, tc.now)
		if (err == nil) != tc.ok {
			t.Fatal(tc, err)
		}
	}
}
