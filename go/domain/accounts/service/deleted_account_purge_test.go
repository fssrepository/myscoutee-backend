package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	assetsapi "github.com/fssrepository/myscoutee-backend/go/domain/assets/transport"
	contentapi "github.com/fssrepository/myscoutee-backend/go/domain/content/transport"
	eventsapi "github.com/fssrepository/myscoutee-backend/go/domain/events/transport"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-backend/go/internal/testhttp"
	support "github.com/fssrepository/myscoutee-base/server/go/common/transport"
	"github.com/fssrepository/myscoutee-base/server/go/domain/accounts/document"
	accounts "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestPurgeConfiguration(t *testing.T) {
	t.Setenv("MYSCOUTEE_REMOTE_ASSET_OWNERSHIP_READS_URL", "")
	if _, err := RemoteProductPurge(); err == nil {
		t.Fatal("missing ownership binding")
	}
	for _, name := range []string{"ASSET_OWNERSHIP_READS", "AFFINITY_PRIVACY", "CONTENT_PRIVACY", "PAYMENT_PRIVACY", "EMAIL_PRIVACY", "EVENT_PRIVACY", "ASSET_PRIVACY", "GLOBAL_IDENTITY_PRIVACY"} {
		key := "MYSCOUTEE_REMOTE_" + name + "_"
		t.Setenv(key+"URL", "https://owner.test")
		credential := "COMMAND_TOKEN"
		if name == "ASSET_OWNERSHIP_READS" {
			credential = "READ_TOKEN"
		}
		t.Setenv(key+credential, strings.Repeat("x", 43))
	}
	owner, err := RemoteProductPurge()
	if err != nil || len(owner.clients) != 8 {
		t.Fatal(err)
	}
	for _, c := range owner.clients {
		c.Close()
	}
	empty, fail := testdb.Rows("data"), testdb.Failure()
	for _, tc := range []struct {
		steps []bson.D
		days  int
	}{
		{[]bson.D{fail}, 0}, {[]bson.D{empty, fail}, 0}, {[]bson.D{empty, empty, empty}, 30},
		{[]bson.D{empty, testdb.Rows("affinityConfigs", bson.M{"jobs": bson.M{"accountPurgeWindowDays": 14}})}, 14},
	} {
		db := testdb.Offline(t, tc.steps...)
		scope, err := owner.Scope(t.Context(), db.DB, nil)
		if (err != nil) != (tc.days == 0) || scope.Days != tc.days {
			t.Fatal(scope, err)
		}
	}
}

type purgeScript struct {
	calls          []string
	failAt         int
	events, assets string
}

func (s *purgeScript) step(key string) bool {
	s.calls = append(s.calls, key)
	return len(s.calls) == s.failAt
}

func (s *purgeScript) fixture(t *testing.T) *accounts.PurgeContext {
	db := testdb.Offline(t)
	job := bson.M{"_id": "job", "userId": "user", "status": "running"}
	db.Respond = func(command string, body bson.M) bson.D {
		coll, _ := body[command].(string)
		name := command + " " + coll
		if command == "findAndModify" {
			fields := body["update"].(bson.M)["$set"].(bson.M)
			for key, value := range fields {
				job[key] = value
			}
			if stage, ok := fields["stage"].(string); ok {
				name = "stage " + stage
			} else {
				name = "remember"
			}
		}
		if s.step(name) {
			return testdb.Failure()
		}
		switch command {
		case "findAndModify":
			return accountResult(job)
		case "find", "aggregate":
			if coll == "assets" {
				return testdb.Rows(coll, bson.M{"assetId": "asset"})
			}
			return testdb.Rows(coll)
		case "distinct":
			return bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{}}}
		case "update", "delete", "insert":
			return testdb.Written(1)
		default:
			t.Fatalf("unexpected %s", name)
			return nil
		}
	}
	return &accounts.PurgeContext{DB: db.DB, Job: &document.AccountPurgeJob{ID: "job", UserID: "user", Status: "running"}}
}

func (s *purgeScript) remote(t *testing.T) ProductPurge {
	client, err := support.NewClient("https://owner.test", strings.Repeat("x", 43), true, time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	client = client.WithTransport(testhttp.Handler(func(w http.ResponseWriter, r *http.Request) {
		if s.step(r.URL.Path) {
			w.WriteHeader(503)
			return
		}
		var input bson.M
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case eventsapi.FindOwned:
			fmt.Fprint(w, s.events)
		case assetsapi.ByOwner:
			fmt.Fprint(w, s.assets)
		default:
			fmt.Fprint(w, `{"completed":true}`)
		}
	}))
	t.Cleanup(client.Close)
	return ProductPurge{clients: map[support.Binding]*support.Client{eventsapi.Privacy: client, assetsapi.Privacy: client, assetsapi.Ownership: client, contentapi.Privacy: client}}
}

func TestRemoteOwnedPurge(t *testing.T) {
	const events = `{"targets":[{"id":"doc","sourceId":"event"},{"id":"other"}]}`
	const assets = `[{"assetId":"asset"}]`
	for _, tc := range []struct {
		events, assets string
		valid          bool
	}{
		{`{}`, assets, false}, {`{"targets":[{"id":""}]}`, assets, false},
		{`{"targets":[{"id":"id","sourceId":" "}]}`, assets, false},
		{events, `null`, false}, {events, `[{"assetId":""}]`, false},
		{`{"targets":[]}`, `[]`, true}, {events, assets, true},
	} {
		s := purgeScript{events: tc.events, assets: tc.assets}
		p := s.fixture(t)
		err := s.remote(t).purgeOwned(t.Context(), p)
		if tc.assets == "null" {
			var remote *support.RemoteError
			if !errors.As(err, &remote) || remote.Code != "INVALID_RESPONSE" || s.calls[len(s.calls)-1] != assetsapi.ByOwner {
				t.Fatal(err, s.calls)
			}
		}
		if (err == nil) != tc.valid {
			t.Fatal(tc, err, s.calls)
		}
		if tc.valid && tc.events == events {
			if !slices.Equal(p.Job.OwnedEventIDs, []string{"event"}) || !slices.Equal(p.Job.OwnedAssetIDs, []string{"asset"}) || s.calls[len(s.calls)-1] != assetsapi.Records {
				t.Fatal(p.Job, s.calls)
			}
		}
	}
	success := purgeScript{events: events, assets: assets}
	p := success.fixture(t)
	if err := success.remote(t).BeforeChat(t.Context(), p); err != nil || !slices.Contains(success.calls, eventsapi.Resources) || success.calls[len(success.calls)-1] != contentapi.PurgeIdeaPosts.Path {
		t.Fatal(err, success.calls)
	}
	for failAt := 1; failAt <= len(success.calls); failAt++ {
		s := purgeScript{events: events, assets: assets, failAt: failAt}
		p := s.fixture(t)
		if err := s.remote(t).BeforeChat(t.Context(), p); err == nil || !slices.Equal(s.calls, success.calls[:failAt]) {
			t.Fatal(failAt, err, s.calls)
		}
	}
}

func TestPurgeStopsOnFailure(t *testing.T) {
	type stage func(ProductPurge, context.Context, *accounts.PurgeContext) error
	for _, tc := range []struct {
		name string
		run  stage
		last string
	}{
		{"before chat", ProductPurge.BeforeChat, "stage idea-posts"},
		{"references", ProductPurge.References, "delete userSessionActions"},
		{"unlink", ProductPurge.Unlink, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := purgeScript{}
			p := s.fixture(t)
			if err := tc.run(ProductPurge{}, t.Context(), p); err != nil || len(s.calls) == 0 || tc.last != "" && !slices.Contains(s.calls, tc.last) {
				t.Fatal(err, s.calls)
			}
			for i, step := range s.calls {
				trial := purgeScript{failAt: i + 1}
				p := trial.fixture(t)
				if err := tc.run(ProductPurge{}, t.Context(), p); err == nil || !slices.Equal(trial.calls, s.calls[:i+1]) {
					t.Fatalf("failure at %s: %v %v", step, err, trial.calls)
				}
			}
		})
	}
}

func TestPurgeRequiresOwnerClient(t *testing.T) {
	owner := ProductPurge{clients: map[support.Binding]*support.Client{}}
	if err := owner.run(t.Context(), nil, eventsapi.PurgeLeaderboard, nil); err != support.ErrInvalid {
		t.Fatal(err)
	}
}
