package transport

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
)

func TestEmailPrivacyRoutes(t *testing.T) {
	const name = "MYSCOUTEE_REMOTE_EMAIL_PRIVACY_COMMAND_TOKEN"
	t.Setenv(name, "")
	if err := RegisterPrivacy(http.NewServeMux(), bootstrap.Databases{}); err == nil {
		t.Fatal("missing token")
	}
	t.Setenv(name, strings.Repeat("x", 48))
	t.Run("invalid author binding", func(t *testing.T) {
		saved := AnonymizeAuthors
		defer func() { AnonymizeAuthors = saved }()
		AnonymizeAuthors.Binding.Name = "invalid name"
		if err := RegisterPrivacy(http.NewServeMux(), bootstrap.Databases{}); err == nil {
			t.Fatal("missing author token")
		}
	})
	mux := http.NewServeMux()
	if err := RegisterPrivacy(mux, bootstrap.Databases{}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{PurgeDeliveryData.Path, AnonymizeAuthors.Path} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != 401 {
			t.Fatal(path, w.Code)
		}
	}
}
