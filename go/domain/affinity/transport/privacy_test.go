package transport

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	support "github.com/fssrepository/myscoutee-base/server/go/common/transport"
)

func TestAffinityPrivacyRoutes(t *testing.T) {
	t.Setenv("MYSCOUTEE_REMOTE_AFFINITY_PRIVACY_COMMAND_TOKEN", strings.Repeat("x", 43))
	actions := []*support.PrivacyAction{&PurgeRatings, &PurgeEdges, &PurgeTasks, &AnonymizeAuthors}
	for _, action := range actions {
		t.Run(action.Operation, func(t *testing.T) {
			original := action.Binding
			defer func() { action.Binding = original }()
			action.Binding.Name = "bad name"
			if err := RegisterPrivacy(http.NewServeMux(), bootstrap.Databases{}); err == nil {
				t.Fatal("invalid binding accepted")
			}
		})
	}
	mux := http.NewServeMux()
	if err := RegisterPrivacy(mux, bootstrap.Databases{}); err != nil {
		t.Fatal(err)
	}
	for _, action := range actions {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", action.Path, nil))
		if w.Code != 401 {
			t.Fatal(action.Operation, w.Code)
		}
	}
}
