package transport

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-backend/go/internal/testhttp"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	support "github.com/fssrepository/myscoutee-base/server/go/common/transport"
)

func TestContentPrivacyRegistration(t *testing.T) {
	token := strings.Repeat("x", 43)
	t.Setenv("MYSCOUTEE_REMOTE_CONTENT_PRIVACY_COMMAND_TOKEN", token)
	t.Setenv("MEDIA_ENABLED", "false")
	actions := []*support.PrivacyAction{&PurgeFeedback, &PurgeReports, &PurgeFeedViews, &PurgeShareTokens, &PurgeIdeaPosts}
	for _, a := range actions {
		t.Run(a.Operation, func(t *testing.T) {
			saved := a.Binding
			defer func() { a.Binding = saved }()
			a.Binding.Name = "invalid name"
			if err := RegisterPrivacy(http.NewServeMux(), bootstrap.Databases{}); err == nil {
				t.Fatal("accepted invalid binding")
			}
		})
	}
	t.Setenv("MEDIA_ENABLED", "true")
	t.Setenv("MEDIA_OBJECT_STORE_ACCESS_KEY", "test")
	t.Setenv("MEDIA_OBJECT_STORE_SECRET_KEY", "test")
	mux := http.NewServeMux()
	db := testdb.Offline(t, testdb.Rows("ideaPosts"))
	if err := RegisterPrivacy(mux, bootstrap.Databases{Demo: db.DB}); err != nil {
		t.Fatal(err)
	}
	for _, a := range actions {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, a.Path, nil))
		if w.Code != http.StatusUnauthorized {
			t.Fatal(a.Path, w.Code)
		}
	}
	client, err := support.NewClient("https://service.test", token, true, time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	client = client.WithTransport(testhttp.Handler(mux.ServeHTTP))
	defer client.Close()
	if err := PurgeIdeaPosts.Run(t.Context(), client.For(true), nil, "viewer"); err != nil {
		t.Fatal(err)
	}
	if len(db.Commands) != 1 || db.Commands[0].Lookup("filter", "$or", "0", "createdUser").StringValue() != "viewer" {
		t.Fatal(db.Commands)
	}
}
