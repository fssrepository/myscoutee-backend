package transport

import (
	"encoding/json"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-backend/go/internal/testhttp"
	"go.mongodb.org/mongo-driver/v2/bson"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	admin "github.com/fssrepository/myscoutee-backend/go/domain/administration/service"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	support "github.com/fssrepository/myscoutee-base/server/go/common/transport"
)

func TestProjectionOnlyAcknowledgesHandledSignals(t *testing.T) {
	token := strings.Repeat("x", 43)
	handler := testhttp.Handler(func(w http.ResponseWriter, r *http.Request) {
		var cmd signalCommand
		if r.Method != "POST" || r.URL.Path != signalPath || r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get(support.ModeHeader) != "DEMO" || json.NewDecoder(r.Body).Decode(&cmd) != nil || cmd.Signal.Revisions["DERIVED"] != 42 {
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(receipt{Handled: cmd.Signal.Producer == "events"})
	})
	client, err := support.NewClient("https://service.test", token, true, time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	client = client.WithTransport(handler)
	defer client.Close()
	for _, producer := range []string{"events", "affinity", "unknown"} {
		err := SendSignal(t.Context(), client.For(true), admin.ProjectionSignal{Producer: producer, Revisions: map[string]int64{"DERIVED": 42}})
		if (err == nil) != (producer == "events") {
			t.Fatalf("%s: %v", producer, err)
		}
	}
}

func TestProjectionRejectsInvalidInputBeforeWriting(t *testing.T) {
	token := strings.Repeat("x", 43)
	t.Setenv("MYSCOUTEE_REMOTE_OPERATIONAL_TELEMETRY_COMMAND_TOKEN", token)
	mux := http.NewServeMux()
	if err := RegisterSignals(mux, bootstrap.Databases{}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		token, body string
		status      int
	}{{"invalid", "{}", 401}, {token, `{"signal":{"producer":"events","revisions":{"DERIVED":0}}}`, 400}, {token, `{"signal":{"producer":"notifications","revisions":{"OTHER":2}}}`, 400}} {
		r := httptest.NewRequest("POST", signalPath, strings.NewReader(tc.body))
		r.Header.Set(support.ModeHeader, "REAL")
		r.Header.Set("Authorization", "Bearer "+tc.token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("got %d want %d", w.Code, tc.status)
		}
	}
}

func TestProjectionSignalRevision(t *testing.T) {
	t.Setenv("MYSCOUTEE_REMOTE_OPERATIONAL_TELEMETRY_COMMAND_TOKEN", "")
	if err := RegisterSignals(http.NewServeMux(), bootstrap.Databases{}); err == nil {
		t.Fatal("missing token")
	}
	token := strings.Repeat("x", 43)
	t.Setenv("MYSCOUTEE_REMOTE_OPERATIONAL_TELEMETRY_COMMAND_TOKEN", token)
	db := testdb.Offline(t, testdb.Written(1))
	mux := http.NewServeMux()
	if err := RegisterSignals(mux, bootstrap.Databases{Real: db.DB}); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", signalPath, strings.NewReader(`{"signal":{"producer":"events","revisions":{"DERIVED":5,"QUEUES":7}}}`))
	r.Header.Set(support.ModeHeader, "REAL")
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 200 || len(db.Commands) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	update := db.Commands[0].Lookup("updates", "0").Document()
	if update.Lookup("q", "_id").StringValue() != "events" || update.Lookup("u", "$max", "queuesRevision").AsInt64() != 7 || update.Lookup("u", "$max", "derivedRevision").AsInt64() != 5 || !update.Lookup("upsert").Boolean() {
		t.Fatal(bson.Raw(update))
	}
	client, err := support.NewClient("https://service.test", token, true, time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	client = client.WithTransport(testhttp.Handler(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer client.Close()
	if err := SendSignal(t.Context(), client.For(false), admin.ProjectionSignal{Producer: "events", Revisions: map[string]int64{"DERIVED": 1}}); err == nil {
		t.Fatal("service unavailable")
	}
}
