package transport

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-backend/go/internal/testhttp"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	support "github.com/fssrepository/myscoutee-base/server/go/common/transport"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestPaymentCommandValidation(t *testing.T) {
	if (paymentCommand{}).valid("pending") {
		t.Fatal("missing scope")
	}
	long := strings.Repeat("x", 513)
	for _, tc := range []struct {
		op string
		q  paymentCommand
	}{
		{"pending", paymentCommand{Actor: long}}, {"queue", paymentCommand{}}, {"queue", paymentCommand{Users: []string{}}}, {"queue", paymentCommand{Actor: "a", Users: []string{}}},
		{"queue", paymentCommand{Actor: "a", Source: "s", Users: []string{long}}},
		{"grant", paymentCommand{}}, {"grant", paymentCommand{Source: "s"}}, {"grant", paymentCommand{Source: "s", Stamp: long}},
		{"basket", paymentCommand{}}, {"basket", paymentCommand{User: "u"}}, {"participants", paymentCommand{Source: " "}},
	} {
		tc.q.Scope.Active = new(true)
		if tc.q.valid(tc.op) {
			t.Fatal(tc.op)
		}
	}
}

var checkoutBindings = []string{"EVENT_PAYMENT_CANCELLATIONS", "EVENT_PAYMENTS", "CHECKOUT_BASKETS"}

func checkoutConfig(t *testing.T, n int) {
	t.Helper()
	for i, name := range checkoutBindings {
		prefix := "MYSCOUTEE_REMOTE_" + name
		token := ""
		if i < n {
			token = strings.Repeat("t", 43)
		}
		t.Setenv(prefix+"_COMMAND_TOKEN", token)
		t.Setenv(prefix+"_URL", "https://checkout.test")
	}
}

func TestCheckoutConfig(t *testing.T) {
	const env = "MYSCOUTEE_REMOTE_PAYMENT_PRIVACY_COMMAND_TOKEN"
	t.Setenv(env, "")
	if err := RegisterPrivacy(http.NewServeMux(), bootstrap.Databases{}); err == nil {
		t.Fatal("missing privacy credential")
	}
	t.Setenv(env, strings.Repeat("p", 43))
	if err := RegisterPrivacy(http.NewServeMux(), bootstrap.Databases{}); err != nil {
		t.Fatal(err)
	}
	for i := range checkoutBindings {
		checkoutConfig(t, i)
		if _, err := NewCheckout(); err == nil {
			t.Fatal(i)
		}
		if err := RegisterCheckout(http.NewServeMux(), bootstrap.Databases{}, jobs.Routing{}); err == nil {
			t.Fatal(i)
		}
	}
}
func checkoutWith(t *testing.T, handler http.HandlerFunc) Checkout {
	t.Helper()
	checkoutConfig(t, 3)
	c, err := NewCheckout()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []**support.Client{&c.requests, &c.baskets, &c.refunds} {
		*p = (*p).WithTransport(testhttp.Handler(handler))
		t.Cleanup((*p).Close)
	}
	return c
}

func TestCheckoutCommands(t *testing.T) {
	ctx := t.Context()
	mux := http.NewServeMux()
	none, fail, ok := testdb.Rows("payments"), testdb.Failure(), testdb.Written(1)
	payment := testdb.Rows("payments", bson.M{"_id": "p", "auditKind": "payment", "userId": "u", "secret": "private"})
	distinct := bson.D{{Key: "ok", Value: 1}, {Key: "values", Value: bson.A{"u"}}}
	db := testdb.Offline(t, ok, none, payment, ok, distinct, fail, none, none, payment, ok, fail, payment, fail)
	c := checkoutWith(t, mux.ServeHTTP)
	if err := RegisterCheckout(mux, bootstrap.Databases{Demo: db.DB}, jobs.Routing{}); err != nil {
		t.Fatal(err)
	}
	box := jobs.Outbox{Demo: true, Group: "group"}
	if err := c.requests.For(true).Post(ctx, paymentRoot+cancellations.Name+"/queue", "queue", 2048, 2048, paymentCommand{}, &support.Receipt{}); err == nil || len(db.Commands) != 0 {
		t.Fatal("invalid command sent to database")
	}
	if err := c.Queue(ctx, box, "s", nil, "u"); err != nil || len(db.Commands) != 0 {
		t.Fatal(err)
	}
	if err := c.Queue(ctx, box, "s", []string{"u"}, "actor"); err != nil {
		t.Fatal(err)
	}
	if rows, err := c.Pending(ctx, jobs.Outbox{Demo: true}, nil, ""); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	rows, err := c.Pending(ctx, box, nil, "s")
	if err != nil || len(rows) != 1 || rows[0]["_id"] != "p" || rows[0]["secret"] != nil {
		t.Fatal(rows, err)
	}
	if err := c.Grant(ctx, box, "s", "stamp"); err != nil {
		t.Fatal(err)
	}
	if ids, err := c.Users(ctx, box, "s", true); err != nil || len(ids) != 1 || ids[0] != "u" {
		t.Fatal(ids, err)
	}
	if _, err := c.Users(ctx, box, "s", false); err == nil {
		t.Fatal("expected query error")
	}
	if yes, err := c.HasPending(ctx, box, "s"); err != nil || yes {
		t.Fatal(yes, err)
	}
	if basket, err := c.Basket(box)(ctx, nil, "u", "s"); err != nil || basket != nil {
		t.Fatal(basket, err)
	}
	if err := c.Acknowledge(ctx, box, rows[0]); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := c.Complete(ctx, box, rows[0], "cancelled"); err == nil {
			t.Fatal("expected completion error")
		}
	}
	if len(db.Commands) != 13 {
		t.Fatal(len(db.Commands))
	}
}

func TestMalformedCheckoutReplies(t *testing.T) {
	ctx := t.Context()
	box := jobs.Outbox{}
	var response string
	c := checkoutWith(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(response))
	})
	for _, response = range []string{"null", "[{}]", `[{"id":""}]`} {
		if _, err := c.Pending(ctx, box, nil, "s"); err == nil {
			t.Fatal(response)
		}
	}
	response = "null"
	if _, err := c.Users(ctx, box, "s", false); err == nil {
		t.Fatal("null users")
	}
	if _, err := c.HasPending(ctx, box, "s"); err == nil {
		t.Fatal("null decision")
	}
	if _, err := c.Basket(box)(ctx, nil, "u", "s"); err == nil {
		t.Fatal("null basket")
	}
	response = "{}"
	if _, err := c.HasPending(ctx, box, "s"); !errors.Is(err, support.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := c.Basket(box)(ctx, nil, "u", "s"); !errors.Is(err, support.ErrInvalid) {
		t.Fatal(err)
	}
}
