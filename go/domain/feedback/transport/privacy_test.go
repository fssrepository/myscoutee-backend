package transport

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
)

func TestPrivacyRouteRequiresToken(t *testing.T) {
	const name = "MYSCOUTEE_REMOTE_FEEDBACK_PRIVACY_COMMAND_TOKEN"
	mux := http.NewServeMux()
	t.Setenv(name, "")
	if err := RegisterPrivacy(mux, bootstrap.Databases{}); err == nil {
		t.Fatal("missing token")
	}
	t.Setenv(name, strings.Repeat("x", 48))
	if err := RegisterPrivacy(mux, bootstrap.Databases{}); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", PurgeFeedback.Path, nil))
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}
