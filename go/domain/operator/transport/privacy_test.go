package transport

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-backend/go/internal/testhttp"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	support "github.com/fssrepository/myscoutee-base/server/go/common/transport"
)

func TestPrivacyUnlink(t *testing.T) {
	const name = "MYSCOUTEE_REMOTE_GLOBAL_IDENTITY_PRIVACY_COMMAND_TOKEN"
	t.Setenv(name, "")
	mux := http.NewServeMux()
	if err := RegisterPrivacy(mux, bootstrap.Databases{}); err == nil {
		t.Fatal("missing token")
	}
	token := strings.Repeat("x", 48)
	t.Setenv(name, token)
	db := testdb.Offline(t, testdb.Rows("links"))
	if err := RegisterPrivacy(mux, bootstrap.Databases{Demo: db.DB}); err != nil {
		t.Fatal(err)
	}
	client, err := support.NewClient("https://service.test", token, true, time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	client = client.WithTransport(testhttp.Handler(mux.ServeHTTP))
	defer client.Close()
	if err := PreparePurgeUnlink.Run(t.Context(), client.For(true), nil, "viewer"); err != nil {
		t.Fatal(err)
	}
	if len(db.Commands) != 1 || db.Commands[0].Lookup("filter", "localUserId").StringValue() != "viewer" {
		t.Fatal(db.Commands)
	}
}
