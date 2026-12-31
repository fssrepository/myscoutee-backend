package testhttp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHandler(t *testing.T) {
	calls := 0
	h := Handler(func(w http.ResponseWriter, _ *http.Request) { calls++; w.WriteHeader(204) })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, "GET", "/", nil)
	req.Body = nil
	res, err := h.RoundTrip(req)
	if err != nil || res.StatusCode != 204 {
		t.Fatal(res, err)
	}
	res.Body.Close()
	cancel()
	if _, err := h.RoundTrip(httptest.NewRequestWithContext(ctx, "GET", "/", nil)); err != context.Canceled || calls != 1 {
		t.Fatal(err, calls)
	}
}
