package service

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

const dayRates = `<Cube time="2025-01-01"><Cube currency="USD" rate="1.25"/></Cube>`

func TestExchangeSourceAndFeedLimits(t *testing.T) {
	const key = "PAYMENT_EXCHANGE_RATE_DEVELOPMENT_HOSTS"
	t.Setenv(key, "")
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SPRING_PROFILES_ACTIVE", "dev")
	if !ValidExchangeSource("", false) || !ValidExchangeSource("http://payment-simulator", false) {
		t.Fatal("missing default")
	}
	t.Setenv("SPRING_PROFILES_ACTIVE", "prod")
	for _, raw := range []string{"%", "/path", "http://payment-simulator", "https://example.test/x#fragment"} {
		if ValidExchangeSource(raw, false) {
			t.Error(raw)
		}
		if _, err := fetchExchangeRates(t.Context(), raw, false); !errors.Is(err, invalidExchange) {
			t.Error(raw, err)
		}
	}
	if plainRate("1e25") != "" {
		t.Fatal("exponent too large")
	}
	for _, feed := range []string{"<Envelope>" + dayRates, `<Cube time="2025-01-01" time="2025-01-02"/>`, `<Cube time="invalid"/>`, `<Cube time="2025-01-01"/>`, `<Cube time="2025-01-01">` + dayRates + "</Cube>", "<Envelope>" + strings.Repeat(dayRates, 401) + "</Envelope>"} {
		if _, err := parseExchangeRates([]byte(feed), "rates", time.Now()); err == nil {
			t.Errorf("accepted invalid feed (%d bytes)", len(feed))
		}
	}
	rows, err := parseExchangeRates([]byte(" \n<Envelope xmlns:z=\"urn:test\">\n"+strings.Replace(dayRates, "<Cube ", "<Cube z:time=\"ignored\" ", 1)+"</Envelope>"), "rates", time.Now())
	if err != nil || len(rows) != 1 {
		t.Fatal(err, rows)
	}
}

func TestExchangeTransportOnlyDialsCheckedAddresses(t *testing.T) {
	t.Setenv("PAYMENT_EXCHANGE_RATE_DEVELOPMENT_HOSTS", "")
	ctx := t.Context()
	const source = "https://rates.example/day"
	ips := []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("8.8.8.8")}
	for _, tc := range []struct {
		ips []netip.Addr
		err error
	}{{nil, io.EOF}, {nil, nil}, {append(ips, netip.MustParseAddr("127.0.0.1")), nil}} {
		_, err := fetchRates(ctx, source, false, func(context.Context, string, string) ([]netip.Addr, error) { return tc.ips, tc.err }, nil, nil)
		if !errors.Is(err, invalidExchange) {
			t.Fatal(err)
		}
	}
	calls := 0
	lookup := func(_ context.Context, network, host string) ([]netip.Addr, error) {
		calls++
		if network != "ip" || host != "rates.example" {
			t.Fatal(network, host)
		}
		return ips, nil
	}
	var attempts []string
	dial := func(_ context.Context, network, addr string) (net.Conn, error) {
		attempts = append(attempts, addr)
		if addr == "8.8.8.8:443" {
			return nil, nil
		}
		return nil, io.EOF
	}
	transport := func(connect exchangeDial) http.RoundTripper {
		tr := exchangeHTTP(connect).(*http.Transport)
		if !tr.DisableKeepAlives {
			t.Fatal("unexpected reuse")
		}
		if _, err := tr.DialContext(ctx, "tcp", "invalid"); err == nil {
			t.Fatal("accepted missing port")
		}
		if _, err := tr.DialContext(ctx, "tcp", "rates.example:80"); !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
		if _, err := tr.DialContext(ctx, "tcp", "rates.example:443"); err != nil {
			t.Fatal(err)
		}
		return cardTransport(func(r *http.Request) string {
			if r.URL.String() != source || r.Method != "GET" {
				t.Fatal(r)
			}
			return dayRates
		})
	}
	rows, err := fetchRates(ctx, source, false, lookup, dial, transport)
	if err != nil || len(rows) != 1 || rows[0]["source"] != "rates.example" || rows[0]["rates"].(bson.M)["USD"] != "1.25" || calls != 1 || !slices.Equal(attempts, []string{"1.1.1.1:80", "8.8.8.8:80", "1.1.1.1:443", "8.8.8.8:443"}) {
		t.Fatal(err, rows, calls, attempts)
	}
}

func TestExchangeHTTPFailures(t *testing.T) {
	t.Setenv("PAYMENT_EXCHANGE_RATE_DEVELOPMENT_HOSTS", "sim")
	for _, tc := range []struct {
		status int
		body   io.ReadCloser
	}{
		{0, nil}, {302, http.NoBody}, {500, http.NoBody}, {200, io.NopCloser(paymentReadFailure{})}, {200, io.NopCloser(strings.NewReader(strings.Repeat("x", exchangeLimit+1)))},
	} {
		transport := func(exchangeDial) http.RoundTripper {
			return paymentResponse(func(r *http.Request) (*http.Response, error) {
				if tc.status == 0 {
					return nil, io.EOF
				}
				return &http.Response{StatusCode: tc.status, Body: tc.body, Header: http.Header{"Location": []string{"https://other.invalid"}}}, nil
			})
		}
		if _, err := fetchRates(t.Context(), "http://sim/day", false, nil, nil, transport); err == nil {
			t.Fatal(tc.status)
		}
	}
}
