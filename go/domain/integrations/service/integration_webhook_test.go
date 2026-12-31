package service

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/domain/integrations/api"
	"github.com/fssrepository/myscoutee-base/server/go/domain/integrations/document"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestWatchResolution(t *testing.T) {
	t.Setenv("INTEGRATION_WEBHOOK_ALLOW_PRIVATE_ADDRESSES", "false")
	t.Setenv("INTEGRATION_WEBHOOK_ALLOW_HTTP", "false")
	for _, raw := range []string{"%", "/path", "https://example.invalid/#fragment", "ftp://example.invalid/path"} {
		if _, _, err := resolveWatchURL(t.Context(), raw, nil); err == nil {
			t.Fatal(raw)
		}
	}
	public := netip.MustParseAddr("8.8.8.8")
	private := netip.MustParseAddr("127.0.0.1")
	for _, tc := range []struct {
		ips []netip.Addr
		err error
		ok  bool
	}{
		{nil, errors.New("offline"), false}, {nil, nil, false}, {[]netip.Addr{public, private}, nil, false}, {[]netip.Addr{public}, nil, true},
	} {
		target, ips, err := resolveWatchURL(t.Context(), "https://example.invalid/path", func(_ context.Context, network, host string) ([]netip.Addr, error) {
			if network != "ip" || host != "example.invalid" {
				t.Fatal(network, host)
			}
			return tc.ips, tc.err
		})
		if (err == nil) != tc.ok || tc.ok && (!slices.Equal(ips, tc.ips) || target.Hostname() != "example.invalid") {
			t.Fatal(target, ips, err)
		}
	}
	t.Setenv("INTEGRATION_WEBHOOK_ALLOW_HTTP", "true")
	t.Setenv("INTEGRATION_WEBHOOK_ALLOW_PRIVATE_ADDRESSES", "true")
	db := testdb.Offline(t, testdb.Written(1), testdb.Written(1), testdb.Written(1))
	if err := EnsureWebhookIndexes(t.Context(), db.DB); err != nil {
		t.Fatal(err)
	}
	got, code := ConfigureWatch(t.Context(), db.DB, &api.IntegrationClientIdentity{TokenID: "token"}, strings.NewReader(`{"callbackUrl":"http://example.invalid/path","enabled":true}`))
	if code != 200 || got["enabled"] != true {
		t.Fatal(got, code)
	}
	if err := DisableTokenWebhooks(t.Context(), db.DB, "token"); err != nil || db.Commands[2].Lookup("updates", "0", "u", "$set", "enabled").Boolean() {
		t.Fatal(err)
	}
}

func TestWatchAddresses(t *testing.T) {
	addrs := []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("2001:db8::1")}
	if _, err := watchAddresses(addrs, nil)(t.Context(), "tcp", "missing-port"); err == nil {
		t.Fatal("missing port")
	}
	for _, ok := range []bool{false, true} {
		var calls []string
		dial := watchAddresses(addrs, func(_ context.Context, network, addr string) (net.Conn, error) {
			calls = append(calls, addr)
			if ok && len(calls) == 2 {
				return nil, nil
			}
			return nil, errors.New("offline")
		})
		_, err := dial(t.Context(), "tcp", "example.invalid:8443")
		if (err == nil) != ok || !slices.Equal(calls, []string{"192.0.2.1:8443", "[2001:db8::1]:8443"}) {
			t.Fatal(calls, err)
		}
	}
}

type watchRoundTrip func(*http.Request) (*http.Response, error)

func (f watchRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestPostWatch(t *testing.T) {
	d := &document.IntegrationWebhookDelivery{ID: "id", PayloadJson: `{"event":"change"}`}
	if _, err := postWatch(t.Context(), "%", d, nil); err == nil {
		t.Fatal("invalid request")
	}
	for _, code := range []int{200, 302} {
		calls := 0
		got, err := postWatch(t.Context(), "https://example.invalid/notify", d, watchRoundTrip(func(req *http.Request) (*http.Response, error) {
			calls++
			data, err := io.ReadAll(req.Body)
			if err != nil || string(data) != d.PayloadJson || req.Method != "POST" || req.Header.Get("Content-Type") != "application/json" || req.Header.Get("X-MyScoutee-Webhook-Id") != "id" {
				t.Fatal(req, err)
			}
			return &http.Response{StatusCode: code, Header: http.Header{"Location": []string{"https://other.invalid"}}, Body: io.NopCloser(strings.NewReader("ok"))}, nil
		}))
		if err != nil || got != code || calls != 1 {
			t.Fatal(got, calls, err)
		}
	}
}

func watchToken() bson.D {
	return testdb.Rows("integrationTokens", bson.M{"_id": "token", "expiresAtIso": "2100-01-01T00:00:00Z"})
}
func watchOwner() bson.D { return testdb.Rows("users", bson.M{"userId": "owner"}) }

func TestSendWatchRechecksSubscriptionAndToken(t *testing.T) {
	t.Setenv("INTEGRATION_WEBHOOK_ALLOW_HTTP", "false")
	t.Setenv("INTEGRATION_WEBHOOK_ALLOW_PRIVATE_ADDRESSES", "false")
	d := &document.IntegrationWebhookDelivery{SubscriptionID: "sub", OwnerUserID: "owner"}
	sub := func(url string) bson.D {
		return testdb.Rows(webhookSubscriptions, bson.M{"tokenId": "token", "callbackUrl": url})
	}
	empty, fail := testdb.Rows(webhookSubscriptions), testdb.Failure()
	for _, tc := range []struct {
		steps  []bson.D
		failed bool
	}{
		{[]bson.D{empty}, false}, {[]bson.D{fail}, true}, {[]bson.D{sub(""), fail}, true}, {[]bson.D{sub(""), testdb.Rows("integrationTokens")}, false},
		{[]bson.D{sub("bad"), watchToken(), watchOwner()}, true},
	} {
		db := testdb.Offline(t, tc.steps...)
		if code, err := SendWatch(t.Context(), db.DB, d); code != 0 || (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
			t.Fatal(code, err, len(db.Commands))
		}
	}
	blocked := errors.New("mock dial")
	for _, allow := range []string{"false", "true"} {
		t.Setenv("INTEGRATION_WEBHOOK_ALLOW_PRIVATE_ADDRESSES", allow)
		db := testdb.Offline(t, sub("https://8.8.8.8/"), watchToken(), watchOwner())
		_, err := sendWatch(t.Context(), db.DB, d, func(_ context.Context, network, addr string) (net.Conn, error) {
			target, err := netip.ParseAddrPort(addr)
			if err != nil || target.Addr().Unmap().String() != "8.8.8.8" || target.Port() != 443 {
				return nil, errors.New("incorrect destination")
			}
			return nil, blocked
		})
		if !errors.Is(err, blocked) {
			t.Fatal(err)
		}
	}
}

func TestWebhookAudience(t *testing.T) {
	fail := testdb.Failure()
	subs := testdb.Rows(webhookSubscriptions, bson.M{"_id": "sub", "tokenId": "token"}, bson.M{"_id": "gone"})
	if _, err := activeSubscriptions(t.Context(), testdb.Offline(t, subs, fail).DB, "owner", "changed"); err == nil {
		t.Fatal("token lookup")
	}
	db := testdb.Offline(t, subs, watchToken(), watchOwner(), testdb.Rows("integrationTokens"))
	audience, err := activeSubscriptions(t.Context(), db.DB, "owner", "changed")
	if err != nil || !slices.Equal(audience.subscriptions, []string{"sub"}) {
		t.Fatal(audience, err)
	}
	if err := audience.enqueue(t.Context(), "asset", "id", bson.M{"bad": make(chan bool)}, nil, false); err == nil {
		t.Fatal("bad payload")
	}
	for _, tc := range []struct {
		key   *string
		reply bson.D
		fail  bool
	}{
		{nil, testdb.Written(1), false}, {nil, testdb.DuplicateKey(), true}, {new("key"), testdb.DuplicateKey(), false}, {new("key"), fail, true},
	} {
		db := testdb.Offline(t, tc.reply)
		audience.db = db.DB
		err := audience.enqueue(t.Context(), "asset", "id", bson.M{"value": "data"}, tc.key, false)
		if (err != nil) != tc.fail || db.Commands[0].Lookup("documents", "0", "subscriptionId").StringValue() != "sub" {
			t.Fatal(err, db.Commands)
		}
	}
}
