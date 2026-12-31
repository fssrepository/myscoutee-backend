package service

import (
	"math"
	"slices"
	"testing"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestAssetPrices(t *testing.T) {
	for _, p := range []*shared.PricingConfig{nil, {}, {Enabled: new(false)}} {
		if assetPriceLabel(p) != nil {
			t.Fatal(p)
		}
	}
	for _, amount := range []*float64{nil, new(-1.0), new(math.NaN()), new(math.Inf(1))} {
		if got := assetPriceLabel(&shared.PricingConfig{Enabled: new(true), BasePrice: amount}); got == nil || *got != "Free borrow" {
			t.Fatal(amount, got)
		}
	}
	p := &shared.PricingConfig{Enabled: new(true), BasePrice: new(1234.5)}
	if got := assetPriceLabel(p); *got != "$1,234" {
		t.Fatal(*got)
	}
	for code, symbol := range map[string]string{"AUD": "A$", "BRL": "R$", "CAD": "CA$", "CNY": "CN¥", "EUR": "€", "GBP": "£", "HKD": "HK$", "ILS": "₪", "INR": "₹", "JPY": "¥", "KRW": "₩", "MXN": "MX$", "NZD": "NZ$", "PHP": "₱", "TWD": "NT$", "USD": "$", "VND": "₫", "XAF": "FCFA", "XCD": "EC$", "XCG": "Cg.", "XOF": "F CFA", "XPF": "CFPF", "XXX": "¤", "CHF": "CHF"} {
		p.Currency = &code
		if got := assetPriceLabel(p); *got != symbol+"1,234" {
			t.Error(code, *got)
		}
	}
	p.Currency = new("INVALID")
	if got := assetPriceLabel(p); *got != "INVALID 1235" {
		t.Fatal(*got)
	}
	for _, value := range []any{1, int32(1), int64(1), 1.0} {
		if got := assetNumber(bson.M{"v": value}, "v"); got == nil || *got != 1 {
			t.Fatal(value)
		}
	}
	for _, v := range []any{nil, math.NaN(), math.Inf(-1)} {
		if assetNumber(bson.M{"v": v}, "v") != nil {
			t.Fatal(v)
		}
	}
}

func TestAssetAudience(t *testing.T) {
	booking := bson.M{"startAtIso": "2099-01-01T00:00:00Z", "endAtIso": "2099-01-02T00:00:00Z", "paymentSessionId": "secret", "acceptedPolicyIds": bson.A{"a", "a"}, "inventoryApplied": true, "quantity": 3, "totalAmount": -1}
	requests := bson.A{bson.M{"id": "a", "userId": "member", "gender": "woman", "status": "accepted", "booking": booking}, bson.M{"id": "b", "userId": "manager", "status": "accepted"}, bson.M{"id": "c", "userId": "owner", "status": "accepted"}, bson.M{"id": "d", "userId": "inactive", "status": "accepted"}, bson.M{"id": "e", "userId": "peer", "status": "pending", "requestedAtIso": "2099-01-01T00:00:00Z"}, bson.M{"id": "f", "requestKind": "manual", "requestedAtIso": "2099-01-01T00:00:00Z"}, bson.M{"id": "g", "status": "D", "requestedAtIso": "2099-01-01T00:00:00Z"}}
	asset := bson.M{"assetId": "a", "ownerUserId": "owner", "requests": requests, "type": "Accommodation", "visibility": "Friends only", "moderationStatus": "accepted", "routes": bson.A{"Home"}, "policiesEnabled": true, "policies": bson.A{42, bson.M{"id": "a"}}, "pricing": bson.M{"enabled": true}}
	member := func(uid, status, role string) bson.M {
		return bson.M{"ownerId": "a", "userId": uid, "status": status, "role": role}
	}
	members := assetRows(bson.M{}, member("peer", "pending", ""), member("gone", "deleted", ""), member("inactive", "accepted", "Member"), member("disabled", "accepted", "Manager"), member("manager", "accepted", "Manager"), member("owner", "accepted", "Admin"))
	users := assetRows(bson.M{"userId": "owner", "images": bson.A{"photo"}}, bson.M{"userId": "manager"}, bson.M{"userId": "member"}, bson.M{"userId": "inactive", "profileStatus": "inactive"})
	audience, err := loadAssetAudience(t.Context(), testdb.Offline(t, members, users).DB, []bson.M{nil, asset})
	if err != nil || !audience.activeManager["a"] || audience.canManage(asset, "member") || !audience.canManage(asset, "manager") {
		t.Fatal(audience, err)
	}
	d, err := audience.detail(asset, "owner", 1)
	if err != nil || len(d.Requests) != 6 || len(d.Policies) != 1 || *d.OwnerAvatarURL != "photo" || d.Metrics.AllItems != 3 || d.Metrics.ActiveItems != 2 || d.Metrics.PendingItems != 1 {
		t.Fatal(d, err)
	}
	for _, r := range d.Requests {
		if slices.Contains(r.MenuActions, "makeManager") != (*r.ID == "a") {
			t.Fatal(r)
		}
		if r.Booking != nil && (r.Booking.PaymentSessionID != nil || len(r.Booking.AcceptedPolicyIDs) > 0) {
			t.Fatal("private booking fields")
		}
	}
	own := audience.requests(asset, "member")[0].Booking
	if *own.PaymentSessionID != "secret" || len(own.AcceptedPolicyIDs) != 1 || *own.Quantity != 3 || !*own.InventoryApplied || *own.TotalAmount != 0 {
		t.Fatal(own)
	}
	if got := assetCard(d); got.LocationLabel != "Home" || got.PolicyCount != 1 {
		t.Fatal(got)
	}
	for _, price := range []bson.M{{"bad": make(chan bool)}, {"basePrice": "bad"}} {
		if _, err := audience.detail(bson.M{"pricing": price}, "", 0); err == nil {
			t.Fatal(price)
		}
	}
}

func TestAssetTakeoverAndRestore(t *testing.T) {
	a := assetAudience{users: map[string]bson.M{"u": {}, "bad": {"status": "B"}, "o": {}}, managers: map[[2]string]bool{}, participants: map[[2]string]bool{}, activeManager: map[string]bool{}}
	asset := bson.M{"ownerUserId": "o", "assetId": "a", "status": "T"}
	if a.canManage(asset, "o") || !slices.Equal(a.menu(asset, "o"), []string{"restore"}) || len(a.menu(asset, "u")) != 0 || len(a.menu(asset, "")) != 0 {
		t.Fatal("trash actions")
	}
	asset["ownerReleasedAtIso"] = "then"
	if len(a.menu(asset, "o")) != 0 {
		t.Fatal("restore after release")
	}
	asset["status"] = "UR"
	for _, id := range []string{"o", "bad", "u"} {
		if !slices.Equal(a.menu(asset, id), []string{"share"}) {
			t.Fatal(id)
		}
	}
	key := [2]string{"a", "u"}
	a.participants[key] = true
	if !slices.Contains(a.menu(asset, "u"), "takeOver") {
		t.Fatal("eligible participant")
	}
	a.activeManager["a"] = true
	if slices.Contains(a.menu(asset, "u"), "takeOver") {
		t.Fatal("manager takes precedence")
	}
	a.managers[key] = true
	if !slices.Contains(a.menu(asset, "u"), "takeOver") {
		t.Fatal("eligible manager")
	}
	if !slices.Equal(a.menu(bson.M{"status": "B", "ownerUserId": "o"}, "o"), []string{"share"}) {
		t.Fatal("blocked asset")
	}
}

func TestQueryMyAssets(t *testing.T) {
	if rows, err := QueryAssets(t.Context(), nil, nil); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	u := bson.M{"userId": "u"}
	rows := assetRows(bson.M{}, bson.M{"assetId": "a", "status": "UR", "ownerUserId": "old", "ownerReleasedAtIso": "then"}, bson.M{"assetId": "b", "status": "UR"}, bson.M{"assetId": "c", "status": "B"}, bson.M{"assetId": "d", "status": "B", "moderationStatus": "blocked"}, bson.M{"assetId": "e", "type": "Supplies", "capacityTotal": 3}, bson.M{"assetId": "f", "type": "Accommodation", "quantity": 2, "visibility": "Invitation only"})
	members := assetRows(bson.M{"ownerId": "a", "userId": "old", "role": "Admin", "status": "accepted"}, bson.M{"ownerId": "a", "userId": "u", "role": "Manager", "status": "accepted"})
	profiles := assetRows(u, bson.M{"userId": "old"})
	got, err := QueryAssets(t.Context(), testdb.Offline(t, rows, members, profiles).DB, u)
	if err != nil || len(got) != 4 || got[0].ID != "a" || got[1].ID != "d" || got[2].Quantity != 3 || got[3].Quantity != 2 {
		t.Fatal(got, err)
	}
	fail := testdb.Failure()
	for _, steps := range [][]bson.D{{fail}, {rows, fail}, {rows, members, fail}, {assetRows(bson.M{"assetId": "a", "pricing": bson.M{"basePrice": "bad"}}), members, profiles}} {
		if _, err := QueryAssets(t.Context(), testdb.Offline(t, steps...).DB, u); err == nil {
			t.Fatal(steps)
		}
	}
	for _, tc := range []struct {
		reply       bson.D
		fail, found bool
	}{{fail, true, false}, {assetRows(), false, false}, {assetRows(bson.M{"assetId": "a"}), false, true}} {
		got, err := ModerationDetail(t.Context(), testdb.Offline(t, tc.reply).DB, "a")
		if (err != nil) != tc.fail || (got != nil) != tc.found {
			t.Fatal(got, err)
		}
	}
}

func accessRule(fact string) bson.D {
	return testdb.Rows("accessPolicyDefinitions", bson.M{"resourceType": "asset", "permission": "manage", "required": bson.A{fact}})
}
func borrowAccess() []bson.D {
	return []bson.D{assetRows(bson.M{"status": "accepted"}), assetRows(), accessRule("acceptedParticipation"), assetRows()}
}
func borrowingEvent() bson.D {
	return assetRows(bson.M{"status": "A", "sourceId": "e", "subEvents": bson.A{bson.M{"id": "other"}, bson.M{"id": "s"}, bson.M{"id": "s", "startAt": "start"}, bson.M{"id": "s", "startAt": "2026-01-01T10:00:00Z", "endAt": "2026-01-02T10:00:00Z"}}})
}

func TestAssetBorrowWindow(t *testing.T) {
	for _, pair := range [][2]string{{"", "s"}, {"e", ""}} {
		if got, err := borrowWindow(t.Context(), nil, pair[0], pair[1]); err != nil || got != nil {
			t.Fatal(got, err)
		}
	}
	for _, event := range []string{"e:s:slot", ":s:slot", "e"} {
		db := testdb.Offline(t, borrowingEvent())
		window, err := borrowWindow(t.Context(), db.DB, event, "s")
		if err != nil || window == nil || *window.EventID != "e" || *window.SubEventID != "s" {
			t.Fatal(event, window, err)
		}
	}
	for _, reply := range []bson.D{assetRows(bson.M{"status": "T"}), assetRows(bson.M{"status": "A"})} {
		if got, err := borrowWindow(t.Context(), testdb.Offline(t, reply).DB, "e", "s"); err != nil || got != nil {
			t.Fatal(got, err)
		}
	}
	if got := requestBooking(bson.M{}); got.Quantity != nil || got.InventoryApplied != nil {
		t.Fatal(got)
	}
}

func TestAssetDetailVisibility(t *testing.T) {
	u := bson.M{"userId": "v"}
	for _, tc := range []struct {
		user           bson.M
		id, event, sub string
	}{{nil, "a", "", ""}, {u, "", "", ""}, {u, "a", "", "s"}, {u, "a", "e", ""}} {
		if got, err := AssetDetail(t.Context(), nil, tc.user, tc.id, tc.event, tc.sub); err != nil || got != nil {
			t.Fatal(got, err)
		}
	}
	empty, fail := assetRows(), testdb.Failure()
	asset := func(owner, status, visibility, moderation string) bson.D {
		return assetRows(bson.M{"assetId": "a", "ownerUserId": owner, "status": status, "visibility": visibility, "moderationStatus": moderation})
	}
	public := asset("o", "active", "Public", "")
	friends := asset("o", "A", "Friends only", "")
	blocked := asset("v", "B", "", "blocked")
	for _, tc := range []struct {
		name        string
		steps       []bson.D
		fail, found bool
	}{
		{"read", []bson.D{fail}, true, false}, {"missing", []bson.D{empty}, false, false}, {"inactive", []bson.D{asset("o", "draft", "", "")}, false, false},
		{"private", []bson.D{asset("o", "A", "Invitation only", "")}, false, false}, {"friends", []bson.D{friends, fail}, true, false},
		{"stranger", []bson.D{friends, empty}, false, false}, {"audience", []bson.D{public, fail}, true, false},
		{"own moderation", []bson.D{blocked, empty, empty}, false, true}, {"hidden", []bson.D{asset("v", "T", "", "")}, false, false},
		{"other", []bson.D{asset("o", "B", "", "blocked")}, false, false},
		{"friend", []bson.D{friends, assetRows(bson.M{"leftUserId": "v", "rightUserId": "o"}), empty, empty}, false, true},
	} {
		db := testdb.Offline(t, tc.steps...)
		got, err := AssetDetail(t.Context(), db.DB, u, "a", "", "")
		if (err != nil) != tc.fail || (got != nil) != tc.found || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.name, got, err, db.Commands)
		}
	}
	for _, tc := range []struct {
		steps       []bson.D
		fail, found bool
	}{
		{[]bson.D{fail}, true, false}, {[]bson.D{empty, empty, empty}, false, false},
		{append(borrowAccess(), fail), true, false}, {append(borrowAccess(), empty), false, false},
		{append(borrowAccess(), borrowingEvent(), blocked), false, false}, {append(borrowAccess(), borrowingEvent(), public, empty, empty), false, true},
	} {
		db := testdb.Offline(t, tc.steps...)
		got, err := AssetDetail(t.Context(), db.DB, u, "a", "e", "s")
		if (err != nil) != tc.fail || (got != nil) != tc.found || got != nil && got.BorrowWindow == nil {
			t.Fatal(got, err, db.Commands)
		}
	}
}
