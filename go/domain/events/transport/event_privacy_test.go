package transport

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-backend/go/internal/testhttp"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	support "github.com/fssrepository/myscoutee-base/server/go/common/transport"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func eventRemote(t *testing.T, mux *http.ServeMux, token string) support.Remote {
	t.Helper()
	client, err := support.NewClient("https://events.test", token, false, time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	client = client.WithTransport(testhttp.Handler(mux.ServeHTTP))
	t.Cleanup(client.Close)
	return client.For(true)
}
func eventError(t *testing.T, err error, want int) {
	t.Helper()
	var remote *support.RemoteError
	if !errors.As(err, &remote) || remote.Status != want {
		t.Fatal(err, want)
	}
}
func TestEventPrivacyRegistration(t *testing.T) {
	const name = "MYSCOUTEE_REMOTE_EVENT_PRIVACY_COMMAND_TOKEN"
	t.Setenv("MEDIA_ENABLED", "true")
	t.Setenv("MEDIA_OBJECT_STORE_ACCESS_KEY", "test")
	t.Setenv("MEDIA_OBJECT_STORE_SECRET_KEY", "test")
	t.Setenv(name, "")
	if err := registerOwned(http.NewServeMux(), bootstrap.Databases{}); err == nil {
		t.Fatal("missing credential")
	}
	t.Setenv(name, strings.Repeat("x", 43))
	for _, a := range []*support.PrivacyAction{&AnonymizeTicketAudit, &PurgeLeaderboard, &AnonymizeSchedulerMarkers, &PurgeActivityMemberships, &PurgeManagedEventAdminReferences} {
		t.Run(a.Operation, func(t *testing.T) {
			saved := a.Binding
			defer func() { a.Binding = saved }()
			a.Binding.Name = "invalid name"
			if err := RegisterPrivacy(http.NewServeMux(), bootstrap.Databases{}); err == nil {
				t.Fatal("invalid binding")
			}
		})
	}
}
func TestEventPurgeCommands(t *testing.T) {
	ctx := t.Context()
	token := strings.Repeat("x", 43)
	t.Setenv("MYSCOUTEE_REMOTE_EVENT_PRIVACY_COMMAND_TOKEN", token)
	t.Setenv("MEDIA_ENABLED", "false")
	mux := http.NewServeMux()
	ok, fail, none := testdb.Written(1), testdb.Failure(), testdb.Rows("events")
	large := make([]bson.M, 4097)
	for i := range large {
		large[i] = bson.M{"_id": "id"}
	}
	db := testdb.Offline(t, testdb.Rows("events", large...), fail, testdb.Rows("events", bson.M{"_id": "doc", "sourceId": "e"}), fail, none, ok, ok, ok, ok, none)
	if err := RegisterPrivacy(mux, bootstrap.Databases{Demo: db.DB}); err != nil {
		t.Fatal(err)
	}
	remote := eventRemote(t, mux, token)
	scope := support.JobScope{Active: new(true)}
	user := support.UserCommand{Scope: scope, UserID: "u"}
	var result Targets
	lookup := func(q support.UserCommand) error {
		return remote.Post(ctx, FindOwned, FindOwned, 2<<20, 8<<20, q, &result)
	}
	eventError(t, lookup(support.UserCommand{}), 400)
	eventError(t, lookup(user), 400)
	eventError(t, lookup(user), 503)
	if err := lookup(user); err != nil || len(result.Targets) != 1 || result.Targets[0].SourceID != "e" || db.Commands[0].Lookup("limit").AsInt64() != 4097 {
		t.Fatal(result, err)
	}
	for _, q := range []Owned{{}, {Scope: scope}, {Scope: scope, Documents: []string{}}} {
		eventError(t, remote.Purge(ctx, DeleteOwned, q), 400)
	}
	empty := []string{}
	if err := remote.Purge(ctx, DeleteOwned, Owned{scope, empty, empty}); err != nil {
		t.Fatal(err)
	}
	owned := Owned{scope, []string{"doc"}, []string{"e"}}
	eventError(t, remote.Purge(ctx, DeleteOwned, owned), 503)
	if err := remote.Purge(ctx, DeleteOwned, owned); err != nil {
		t.Fatal(err)
	}
	eventError(t, remote.Purge(ctx, AssetMembers, support.PurgeIDs{}), 400)
	if err := remote.Purge(ctx, AssetMembers, support.PurgeIDs{Scope: scope, IDs: []string{"asset"}}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []ResourceCommand{{}, {UserCommand: user}, {UserCommand: user, EventIDs: empty}} {
		eventError(t, remote.Purge(ctx, Resources, q), 400)
	}
	if err := remote.Purge(ctx, Resources, ResourceCommand{user, empty, empty}); err != nil {
		t.Fatal(err)
	}
	if len(db.Commands) != 10 || db.Commands[7].Lookup("deletes", "0", "q", "ownerType").StringValue() != "asset" {
		t.Fatal(db.Commands)
	}
}

func TestCheckoutMembershipCommands(t *testing.T) {
	ctx := t.Context()
	const name = "MYSCOUTEE_REMOTE_CHECKOUT_MEMBERSHIPS_COMMAND_TOKEN"
	t.Setenv(name, "")
	if err := RegisterMemberships(http.NewServeMux(), bootstrap.Databases{}, nil, nil, nil); err == nil {
		t.Fatal("missing token")
	}
	token := strings.Repeat("x", 43)
	t.Setenv(name, token)
	rules := testdb.Rows("rules", bson.M{"ruleKey": "event-cancellation", "baseGroupId": "other"}, bson.M{"ruleKey": "event-cancellation"}, bson.M{"ruleKey": "event-checkout-basket-purge"}, bson.M{"ruleKey": "event-checkout-basket-purge", "baseGroupId": "group"})
	db := testdb.Offline(t, testdb.Failure(), rules)
	mux := http.NewServeMux()
	regs := []*jobs.NotificationRuleRegistry{{}, {DB: db.DB}}
	finished, expired := 0, 0
	if err := RegisterMemberships(mux, bootstrap.Databases{Demo: db.DB}, regs, func(_ context.Context, j jobs.JobRule) error {
		finished++
		if j.Group != nil {
			t.Fatal(j)
		}
		return nil
	}, func(_ context.Context, j jobs.JobRule, id, user, now string) error {
		expired++
		if j.Group == nil || *j.Group != "group" || id != "e" || user != "u" || now != "now" {
			t.Fatal(j, id, user, now)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	remote := eventRemote(t, mux, token)
	for _, scope := range []support.JobScope{{}, {Active: new(false)}} {
		eventError(t, remote.Purge(ctx, checkoutRoot+"expire", membershipCommand{Scope: scope}), 400)
	}
	long := strings.Repeat("x", 513)
	for _, q := range [][3]string{{"e", "", "now"}, {"", "u", "now"}, {"", "", "now"}, {"e", "u", ""}, {"e", long, "now"}, {long, "u", "now"}, {"e", "u", long}} {
		eventError(t, SendMembership(ctx, remote, nil, q[0], q[1], q[2]), 400)
	}
	eventError(t, SendMembership(ctx, remote, nil, "", "", ""), 503)
	if err := SendMembership(ctx, remote, nil, "", "", ""); err != nil {
		t.Fatal(err)
	}
	eventError(t, SendMembership(ctx, remote, new("missing"), "e", "u", "now"), 400)
	if err := SendMembership(ctx, remote, new("group"), "e", "u", "now"); err != nil || expired != 1 || finished != 1 {
		t.Fatal(err, expired, finished)
	}
}
