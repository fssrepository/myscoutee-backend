package registry

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/fssrepository/myscoutee-backend/go/domain/registry/config"
	"github.com/fssrepository/myscoutee-backend/go/internal/testhttp"
	"github.com/fssrepository/myscoutee-base/server/go/common/security/crypto"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
)

const scope = "test.local"
const endpoint = "https://registry.test"
const stamp = "2026-03-02T10:00:00Z"
const depID = "dep_0123456789abcdef0123456789abcdef"
const batchID = "batch_0123456789abcdef0123456789abcdef"
const groupID = "opg_0123456789abcdef0123456789abcdef"
const hash = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func testSigner(t *testing.T) *Signer {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return &Signer{key, base64.StdEncoding.EncodeToString(der), crypto.SHA256(der)}
}
func keyID(s *Signer) string {
	der, _ := base64.StdEncoding.DecodeString(s.PublicKey)
	return p.RegistryKeyID(der)
}
func clientConfig() config.Registry {
	return config.Registry{BaseURL: endpoint, Enabled: true, OutboundAllowed: true, Confirmed: true, Scope: scope, SoftwareVersion: "a b", MaxResponseBytes: 1 << 20}
}
func offlineClient(t *testing.T, c config.Registry, reply testhttp.Handler) *Client {
	t.Helper()
	client, err := NewClient(c)
	if err != nil {
		t.Fatal(err)
	}
	client.http.Transport = reply
	t.Cleanup(client.Close)
	return client
}
func response(value any) testhttp.Handler {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(value)
	}
}
func TestRegistryClientPolicy(t *testing.T) {
	for _, url := range []string{"%", "https://", "https://u@host", "https://host?q", "https://host/path", "ftp://host"} {
		if _, err := Origin(url); err == nil {
			t.Fatal(url)
		}
	}
	for _, tc := range []struct {
		url      string
		http, ok bool
	}{
		{"off", false, false}, {"blocked", false, false}, {"%", false, false}, {"https://host/", false, true}, {"http://localhost", false, false}, {"http://127.0.0.1", true, true}, {"http://other", true, false}, {"http://host", true, true},
	} {
		c := clientConfig()
		c.BaseURL = tc.url
		c.AllowHTTP = tc.http
		c.HTTPHosts = "extra, HOST"
		c.Enabled = tc.url != "off"
		c.OutboundAllowed = tc.url != "blocked"
		client, err := NewClient(c)
		if (err == nil) != tc.ok {
			t.Fatal(tc, err)
		}
		if client != nil {
			tr := client.http.Transport.(*http.Transport)
			if tr.Proxy != nil || !tr.DisableCompression || strings.HasSuffix(client.Config.BaseURL, "/") || client.http.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
				t.Fatal(tc)
			}
			client.Close()
		}
	}
}

type registryTransport func(*http.Request) (*http.Response, error)

func (f registryTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestRegistryRequest(t *testing.T) {
	ctx := t.Context()
	client := offlineClient(t, clientConfig(), nil)
	var dst map[string]string
	if client.request(ctx, "/", make(chan bool), &dst) == nil || client.request(ctx, "/%", nil, &dst) == nil {
		t.Fatal("request validation")
	}
	for _, tc := range []struct {
		status           int
		data, kind, code string
	}{
		{200, "{}", "Application/JSON; charset=utf-8", ""}, {200, "null", "application/json", "registry_unavailable"}, {200, "?", "application/json", "registry_unavailable"}, {200, "{}", "text/plain", "registry_invalid_content_type"},
		{199, "?", "", "registry_http_199"}, {302, "{}", "", "registry_http_302"}, {403, `{"error":{"code":" denied ","message":" user "}}`, "", "denied"}, {200, strings.Repeat("x", 101), "", "registry_response_too_large"},
	} {
		client.Config.MaxResponseBytes = 100
		client.http.Transport = testhttp.Handler(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("User-Agent") != "myscoutee-backend/a_b" {
				t.Fatal(r)
			}
			w.Header().Set("Content-Type", tc.kind)
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.data)
		})
		err := client.request(ctx, "/api", true, &dst)
		var h *HTTPError
		if tc.code == "" && err != nil || tc.code != "" && (!errors.As(err, &h) || err.Error() != tc.code || tc.code == "denied" && h.Message != "user") {
			t.Fatal(tc, err)
		}
	}
	client.http.Transport = registryTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/fail" {
			return nil, io.ErrUnexpectedEOF
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(iotest.ErrReader(io.ErrUnexpectedEOF))}, nil
	})
	for _, path := range []string{"/fail", "/read"} {
		if err := client.request(ctx, path, nil, &dst); err == nil || err.Error() != "registry_unavailable" {
			t.Fatal(err)
		}
	}
}
func TestInspectRegistry(t *testing.T) {
	s := testSigner(t)
	v := p.RegistryIdentity{ProtocolVersion: p.Version, RegistryScope: scope, RegistryKeyID: keyID(s), RegistryPublicKey: s.PublicKey}
	v.Signature = s.Sign(p.RegistryIdentityMessage(p.Version, scope, keyID(s), s.PublicKey))
	c := offlineClient(t, clientConfig(), response(v))
	got, err := c.Inspect(t.Context())
	if err != nil || got.Fingerprint != s.Fingerprint || got.Endpoint != endpoint+p.IdentityPath {
		t.Fatal(got, err)
	}
	if _, err = verifyIdentity(endpoint, "", "", v); err != nil {
		t.Fatal(err)
	}
	if _, err = verifyIdentity(endpoint, scope, hash, v); err == nil {
		t.Fatal("fingerprint")
	}
	if _, err = verifyIdentity(endpoint, "other", "", v); err == nil {
		t.Fatal("scope")
	}
	for _, change := range []func(*p.RegistryIdentity){
		func(q *p.RegistryIdentity) { q.ProtocolVersion = "" }, func(q *p.RegistryIdentity) { q.RegistryScope = "" }, func(q *p.RegistryIdentity) { q.RegistryPublicKey = "" }, func(q *p.RegistryIdentity) { q.RegistryKeyID = "" }, func(q *p.RegistryIdentity) { q.Signature = "" }, func(q *p.RegistryIdentity) { q.Signature = s.Sign(nil) },
	} {
		q := v
		change(&q)
		if _, err = verifyIdentity(endpoint, scope, s.Fingerprint, q); err == nil {
			t.Fatal(q)
		}
	}
	c.http.Transport = response(nil)
	if _, err = c.Inspect(t.Context()); err == nil {
		t.Fatal("null")
	}
}
