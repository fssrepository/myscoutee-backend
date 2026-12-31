package service

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func basketRow() bson.M {
	return bson.M{"itemId": "i", "sourceId": "e", "label": "Ticket", "currency": "EUR", "amount": int64(3), "status": "waiting", "quantity": 2}
}

func TestBasketReadAndApproval(t *testing.T) {
	ctx := t.Context()
	none, fail := payRows(), testdb.Failure()
	for _, ids := range [][2]string{{"", "e"}, {"u", ""}} {
		if basket, err := LoadBasket(ctx, nil, ids[0], ids[1]); basket != nil || err != nil {
			t.Fatal(basket, err)
		}
	}
	for _, bad := range []bson.M{{}, {"_id": "a"}, {"_id": "a", "sourceId": "e"}} {
		if got := basketItem(bad); got != nil {
			t.Fatal(got)
		}
	}
	oid := bson.NewObjectID()
	row := basketRow()
	row["slotSourceId"] = "slot"
	row["selectedDateKey"] = "day"
	row["checkoutSessionId"] = "session"
	row["expiresAtIso"] = "2099-01-01T12:00:00Z"
	row["appliedPromoCodes"] = bson.A{"offer", "OFFER"}
	price := bson.M{"label": "Seat", "amount": 2.5, "multiplier": 2, "detail": " Basic "}
	row["pricingSummaryRows"] = bson.A{nil, bson.M{}, price, bson.M{"label": "Info"}}
	line := bson.M{"_id": oid, "label": "Extra", "sourceId": "e", "pricingSummaryRows": bson.A{price}}
	db := testdb.Offline(t, payRows(bson.M{}, row, line))
	b, expired, err := ApprovalPayment(ctx, db.DB, "u", "e", "", "")
	if err != nil || expired || b == nil || b.Status != "waiting" || b.TotalAmount != 6 || b.Items[1].ID != oid.Hex() || !slices.Equal(b.AppliedPromoCodes, []string{"OFFER"}) || *b.SlotSourceID != "slot" {
		t.Fatal(b, err)
	}
	// Currency is part of the grouping key.
	if len(b.PricingSummaryRows) != 3 || b.PricingSummaryRows[1].Amount != nil {
		t.Fatal(b.PricingSummaryRows)
	}
	line["currency"] = "EUR"
	b, err = LoadBasket(ctx, testdb.Offline(t, payRows(row, line)).DB, "u", "e")
	if err != nil || len(b.PricingSummaryRows) != 2 || *b.PricingSummaryRows[0].Amount != 10 || b.PricingSummaryRows[0].Multiplier != 4 {
		t.Fatal(b, err)
	}
	invalid := basketRow()
	invalid["expiresAtIso"] = "invalid"
	for _, tc := range []struct {
		steps           []bson.D
		expired, failed bool
	}{
		{[]bson.D{fail}, false, true}, {[]bson.D{none, none}, false, false}, {[]bson.D{none, fail}, false, true}, {[]bson.D{none, payRows(row)}, true, false},
		{[]bson.D{payRows(invalid)}, false, true}, {[]bson.D{payRows(basketRow())}, false, false},
	} {
		_, expired, err := ApprovalPayment(ctx, testdb.Offline(t, tc.steps...).DB, "u", "e", "start", "end")
		if expired != tc.expired || (err != nil) != tc.failed {
			t.Fatal(tc, expired, err)
		}
	}
}

func TestCheckoutStateCounters(t *testing.T) {
	ctx := t.Context()
	fail, zero, ok := testdb.Failure(), testdb.Written(0), testdb.Written(1)
	for _, steps := range [][]bson.D{{fail}, {ok, fail}, {zero, fail}} {
		if _, err := changeTracked(ctx, testdb.Offline(t, steps...).DB, nil, bson.M{}, bson.M{}, false); err == nil {
			t.Fatal("missing error")
		}
	}
	user := bson.M{"userId": "u"}
	for _, tc := range []struct {
		u      bson.M
		source string
		steps  []bson.D
		fail   bool
	}{
		{nil, "e", nil, false}, {user, "", nil, false}, {bson.M{"userId": "u", "workspaceGroupId": "custom"}, "e", []bson.D{fail}, true}, {user, "e", []bson.D{fail}, true},
	} {
		if _, err := UpdateBasketState(ctx, testdb.Offline(t, tc.steps...).DB, tc.u, dto.CheckoutStateChange{SourceID: tc.source}); (err != nil) != tc.fail {
			t.Fatal(tc, err)
		}
	}
	for _, state := range []string{"waiting", "pay", "cancelled", "failed"} {
		db := testdb.Offline(t, ok, ok, zero, payRows())
		q := dto.CheckoutStateChange{SourceID: "e", CheckoutState: state, CheckoutSessionID: "s"}
		if state == "failed" {
			q.ResultState = "deleted"
		}
		if _, err := UpdateBasketState(ctx, db.DB, user, q); err != nil {
			t.Fatal(err)
		}
		fields := db.Commands[0].Lookup("updates", "0", "u", "$set").Document()
		if fields.Lookup("checkoutSessionId").StringValue() != "s" || fields.Lookup("pendingCounterTracked").Boolean() != (state == "waiting") {
			t.Fatal(fields)
		}
	}
}

func TestSaveCheckoutBasket(t *testing.T) {
	user := bson.M{"userId": "u"}
	fail, zero, ok := testdb.Failure(), testdb.Written(0), testdb.Written(1)
	past, future := payRows(bson.M{"startAtIso": "2000-01-01T10:00:00Z"}), payRows(bson.M{"startAtIso": "2099-01-01T10:00:00Z"})
	req := dto.CheckoutRequest{SourceID: "e"}
	if _, code := SaveBasket(t.Context(), nil, nil, &req); code != 401 {
		t.Fatal(code)
	}
	if _, code := SaveBasket(t.Context(), nil, user, &dto.CheckoutRequest{}); code != 200 {
		t.Fatal(code)
	}
	if _, code := SaveBasket(t.Context(), testdb.Offline(t, fail).DB, bson.M{"userId": "u", "workspaceGroupId": "custom"}, &req); code != 503 {
		t.Fatal(code)
	}
	for _, tc := range []struct {
		name, kind, state, result string
		steps                     []bson.D
		want                      int
	}{
		{"lookup", "event", "", "", []bson.D{fail}, 503}, {"expired", "sub_event", "", "", []bson.D{past}, 409},
		{"retire", "resource", "", "", []bson.D{fail}, 503}, {"duplicate", "resource", "", "", []bson.D{zero, zero, testdb.DuplicateKey()}, 409},
		{"write", "resource", "", "", []bson.D{zero, zero, fail}, 503}, {"counter", "resource", "", "", []bson.D{zero, zero, ok, fail}, 503},
		{"reload", "resource", "cancelled", "", []bson.D{zero, zero, ok, fail}, 503},
		{"deleted", "resource", "confirmed", "deleted", []bson.D{zero, zero, ok, payRows()}, 200},
		{"payment", "event", "pay", "", []bson.D{past, zero, zero, ok, payRows()}, 200},
		{"tracked", "event", "waiting", "", []bson.D{future, zero, zero, ok, ok, payRows(basketRow())}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := &dto.CheckoutBasketItem{Kind: tc.kind, ResultState: tc.result, Label: "Ticket"}
			if tc.result != "" {
				item.PricingSummaryRows = []dto.PricingSummaryRow{}
			}
			q := dto.CheckoutRequest{SourceID: "e", CheckoutState: tc.state, AppliedPromoCodes: []string{" code "}, BasketItems: []*dto.CheckoutBasketItem{nil, item}}
			db := testdb.Offline(t, tc.steps...)
			got, code := SaveBasket(t.Context(), db.DB, user, &q)
			if code != tc.want {
				t.Fatal(code, len(db.Commands))
			}
			if tc.name == "tracked" {
				doc := db.Commands[3].Lookup("documents", "0").Document()
				if got == nil || doc.Lookup("appliedPromoCodes", "0").StringValue() != "CODE" || !doc.Lookup("pendingCounterTracked").Boolean() {
					t.Fatal(got, doc)
				}
			}
		})
	}
}

func TestReservationFinalization(t *testing.T) {
	ctx := t.Context()
	none, fail, zero := payRows(), testdb.Failure(), testdb.Written(0)
	for _, steps := range [][]bson.D{{fail}, {payRows(bson.M{"workspaceGroupId": "custom"}), fail}, {none, fail}, {none, zero, zero, fail}} {
		if err := FinalizeReservation(ctx, testdb.Offline(t, steps...).DB, "u", "e", false); err == nil {
			t.Fatal("missing error")
		}
	}
	if err := FinalizeReservation(ctx, testdb.Offline(t, none, zero, zero, none).DB, "u", "e", true); err != nil {
		t.Fatal(err)
	}
	if err := finalizeBasketReservation(ctx, testdb.Offline(t, none, zero, zero).DB, "u", "e", false, true); err != nil {
		t.Fatal(err)
	}
	if err := RetireCancelledReservations(ctx, nil, "e", nil); err != nil {
		t.Fatal(err)
	}
	if err := RetireCancelledReservations(ctx, testdb.Offline(t, fail).DB, "e", []string{"u"}); err == nil {
		t.Fatal("missing error")
	}
	if err := RetireCancelledReservations(ctx, testdb.Offline(t, none, zero, zero).DB, "e", []string{"u"}); err != nil {
		t.Fatal(err)
	}
}

func TestActiveCheckoutReservations(t *testing.T) {
	slot := bson.M{"kind": "event", "slotSourceId": "s", "userId": "u", "quantity": 2}
	extra := bson.M{"kind": "sub_event", "subEventId": "x", "itemId": "i"}
	db := testdb.Offline(t, payRows(slot, slot, extra, bson.M{"kind": "event"}, bson.M{}))
	counts, err := ActiveReservations(t.Context(), db.DB, "e")
	if err != nil || counts.Slots["s"] != 2 || counts.Optional["x"] != 1 || len(counts.Slots) != 1 {
		t.Fatal(counts, err)
	}
	if _, err := ActiveReservations(t.Context(), testdb.Offline(t, testdb.Failure()).DB, "e"); err == nil {
		t.Fatal("missing error")
	}
	registry := bson.NewRegistry()
	registry.RegisterTypeDecoder(reflect.TypeFor[bson.M](), bson.ValueDecoderFunc(func(bson.DecodeContext, bson.ValueReader, reflect.Value) error { return errors.New("bad reservation") }))
	broken := testdb.Offline(t, payRows(slot)).DB.Client().Database("test", options.Database().SetRegistry(registry))
	if _, err := ActiveReservations(t.Context(), broken, "e"); err == nil {
		t.Fatal("invalid reservation")
	}
}

func TestCheckoutCardPrecedence(t *testing.T) {
	for _, uid := range []string{"", "u"} {
		if _, _, err := LoadCardStates(t.Context(), nil, uid, nil); err != nil {
			t.Fatal(err)
		}
	}
	ids := []string{"a", "b", "c", "d"}
	if _, _, err := LoadCardStates(t.Context(), testdb.Offline(t, testdb.Failure()).DB, "u", ids); err == nil {
		t.Fatal("missing error")
	}
	item := func(id, state, status string) bson.M {
		return bson.M{"sourceId": id, "resultState": state, "status": status}
	}
	rows := payRows(bson.M{}, item("a", "deleted", ""), item("a", "succeeded", "pay"), item("a", "deleted", ""), item("b", "pending", "waiting"), item("b", "succeeded", "approval-pending"), item("b", "failed", "pay"), item("b", "pending", ""), item("c", "succeeded", ""), item("d", "pending", "approval-pending"))
	states, reasons, err := LoadCardStates(t.Context(), testdb.Offline(t, rows).DB, "u", ids)
	if err != nil || states["a"] != "succeeded" || reasons["a"] != "" || states["b"] != "failed" || reasons["b"] != "waitlist" || reasons["d"] != "approval" {
		t.Fatal(states, reasons, err)
	}
}

func TestAttachExploreBaskets(t *testing.T) {
	cards := []dto.Event{
		{ID: new("e"), CheckoutResultState: new("pending")}, {ID: new("f"), CheckoutResultState: new("failed")},
		{ID: new("paid"), CheckoutResultState: new("succeeded")}, {ID: new("empty")}, {},
	}
	if err := AttachExploreBaskets(t.Context(), nil, "u", cards[2:]); err != nil {
		t.Fatal(err)
	}
	if err := AttachExploreBaskets(t.Context(), nil, "", cards); err != nil {
		t.Fatal(err)
	}
	f := basketRow()
	f["sourceId"] = "f"
	db := testdb.Offline(t, payRows(basketRow(), f, basketRow()))
	if err := AttachExploreBaskets(t.Context(), db.DB, "u", cards); err != nil {
		t.Fatal(err)
	}
	if len(db.Commands) != 1 || db.Commands[0].Lookup("filter", "userId").StringValue() != "u" {
		t.Fatal(db.Commands)
	}
	ids := db.Commands[0].Lookup("filter", "sourceId", "$in").Array()
	if ids.String() != `["e","f"]` {
		t.Fatal(ids)
	}
	if len(cards[0].CheckoutBasket.Items) != 2 || len(cards[1].CheckoutBasket.Items) != 1 || cards[1].CheckoutBasket.SourceID != "f" || cards[2].CheckoutBasket != nil {
		t.Fatal(cards)
	}
	if AttachExploreBaskets(t.Context(), testdb.Offline(t, testdb.Failure()).DB, "u", cards) == nil {
		t.Fatal("missing read error")
	}
}
