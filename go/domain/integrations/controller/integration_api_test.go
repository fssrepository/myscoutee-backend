package controller

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	chat "github.com/fssrepository/myscoutee-base/server/go/domain/chat/controller"
	"github.com/fssrepository/myscoutee-base/server/go/domain/integrations/api"
	"github.com/fssrepository/myscoutee-base/server/go/domain/integrations/config"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/integrations/controller"
	"github.com/fssrepository/myscoutee-base/server/go/domain/integrations/dto"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestIntegrationImportDocuments(t *testing.T) {
	const body = `{"items":[{"id":"asset","title":"First"}]}`
	for _, tc := range []struct {
		media, body string
		want        int
	}{
		{"application/json", body, 200},
		{"application/json; charset=utf-8", body + "\n", 200},
		{"application/json", "{", 400},
		{"application/json", body + " {}", 400},
		{"application/json", body + strings.Repeat(" ", 10<<20), 400},
		{"multipart/form-data", "invalid", 400},
		{"text/plain", body, 415},
		{";", body, 415},
	} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.media)
		got, images, status := parseImport(r)
		if status != tc.want {
			t.Errorf("%s (%d bytes): status %d, want %d", tc.media, len(tc.body), status, tc.want)
		}
		if status == 200 && (len(images) != 0 || len(got.Items) != 1 || *got.Items[0].Title != "First") {
			t.Fatal(got, images)
		}
	}
	for _, tc := range []struct {
		name  string
		parts []string
		want  int
	}{
		{"image before request", []string{"ASSET", "request"}, 200},
		{"no request", []string{"asset"}, 400},
		{"repeated request", []string{"request", "request"}, 400},
		{"duplicate image", []string{"request", "ASSET", "asset"}, 400},
		{"missing file", []string{"request", "text"}, 400},
		{"invalid document", []string{"bad"}, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			writer := multipart.NewWriter(&buf)
			for _, part := range tc.parts {
				var err error
				switch part {
				case "request":
					err = writer.WriteField("request", body)
				case "bad":
					err = writer.WriteField("request", body+" {}")
				case "text":
					err = writer.WriteField("asset", "not a file")
				default:
					var out io.Writer
					out, err = writer.CreateFormFile(part, "photo.png")
					if err == nil {
						_, err = io.WriteString(out, "image")
					}
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest("POST", "/", &buf)
			r.Header.Set("Content-Type", writer.FormDataContentType())
			got, images, status := parseImport(r)
			if status != tc.want {
				t.Fatal(status)
			}
			if status == 200 && (len(got.Items) != 1 || len(images) != 1 || images["asset"].Name != "photo.png" || string(images["asset"].Data) != "image") {
				t.Fatal(got, images)
			}
		})
	}
}

func TestIntegrationRoutePermissionsAndInput(t *testing.T) {
	routes := map[string]base.ClientHandler{}
	bind := func(route string, h base.ClientHandler) {
		if routes[route] != nil {
			t.Fatal("duplicate route", route)
		}
		routes[route] = h
	}
	Register(bind, redis.Client{}, nil)
	RegisterDomain(bind, chat.ChatState{})
	client := &config.Client{IntegrationClientIdentity: &api.IntegrationClientIdentity{OwnerUserID: "owner", AccessMode: dto.Read}}
	for route, h := range routes {
		method, path, _ := strings.Cut(route, " ")
		t.Run(route, func(t *testing.T) {
			r := httptest.NewRequest(method, path, nil)
			client.Admin = true
			if _, status := h(client, r); status != http.StatusForbidden {
				t.Errorf("admin %d", status)
			}
			client.Admin = false
			if !strings.Contains(route, "/query/operator/") {
				client.Operator = true
				if _, status := h(client, r); status != http.StatusForbidden {
					t.Errorf("operator %d", status)
				}
				client.Operator = false
			}
		})
	}
	for _, tc := range []struct{ route, q, body string }{
		{"POST /integrations/v1/groups/{groupId}/invites", "", "{} {}"},
		{"POST /integrations/v1/events/{eventId}/invites", "", "{"},
		{"GET /integrations/v1/events/{eventId}/encounters", "?offset=bad", ""},
		{"GET /integrations/v1/events/{eventId}/encounters", "?limit=999999999999", ""},
	} {
		method, path, _ := strings.Cut(tc.route, " ")
		if _, status := routes[tc.route](client, httptest.NewRequest(method, path+tc.q, strings.NewReader(tc.body))); status != 400 {
			t.Fatal(tc.route, status)
		}
	}
	for _, read := range []base.ClientHandler{readAssets, readEvents, readRatings, readGroups} {
		if _, status := read(client, httptest.NewRequest("GET", "/?limit=101", nil)); status != 400 {
			t.Error(status)
		}
	}
}

func TestIntegrationReceiptAndDetail(t *testing.T) {
	row := bson.M{"id": "id", "status": "ready", "version": 2, "private": "never"}
	if got, status := receipt(row, 200); status != 200 || len(got) != 3 || got["id"] != "id" || got["version"] != 2 || got["status"] != "ready" {
		t.Fatal(got, status)
	}
	if got, status := receipt(row, 409); status != 409 || got != nil {
		t.Fatal(got, status)
	}
	if got, status := readDetail(row); status != 200 || got["id"] != "id" {
		t.Fatal(got, status)
	}
	for _, bad := range []any{make(chan int), []string{"x"}} {
		if got, status := readDetail(bad); status != 503 || got != nil {
			t.Fatal(got, status)
		}
	}
	if n, ok := pageLimit(httptest.NewRequest("GET", "/", nil)); !ok || n != 20 {
		t.Fatal(n, ok)
	}
}
