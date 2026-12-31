package registry

import (
	"encoding/json"
	"github.com/fssrepository/myscoutee-backend/go/internal/testhttp"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"net/http"
	"testing"
)

const settlement = "stl_1123456789abcdef0123456789abcdef"
const earlier = "stl_0123456789abcdef0123456789abcdef"

func settlementItem() p.SettlementHistoryItem {
	return p.SettlementHistoryItem{Period: "2026-03", CurrencyCode: "EUR", FractionDigits: 2, SettlementID: settlement, Revision: 1, BeneficiaryType: p.SettlementBeneficiaryOperator, BeneficiaryID: groupID, ShareNumerator: "1", ShareDenominator: "2", ThroughLedgerIndex: 1, SourceFingerprint: hash, SettlementHash: hash, AcceptedAt: stamp, ValuationRulesetVersion: p.SettlementValuationRulesetVersion, ValuationIsNonBinding: true, BaseValuationMultiplierBasisPoints: 10000, EffectiveValuationMultiplierBasisPoints: 10000}
}
func TestSettlementQuery(t *testing.T) {
	valid := p.SettlementQueryRequest{Limit: 2, CurrencyCode: "EUR", FromPeriod: "2026-01", ThroughPeriod: "2026-04", AfterPeriod: "2026-03", AfterSettlementID: earlier}
	if !ValidSettlementQuery(valid) || !ValidSettlementQuery(p.SettlementQueryRequest{Limit: 1}) || !validSettlement(valid, settlementItem()) {
		t.Fatal(valid)
	}
	for i, change := range []func(*p.SettlementQueryRequest){
		func(v *p.SettlementQueryRequest) { v.CurrencyCode = "bad" },
		func(v *p.SettlementQueryRequest) { v.FromPeriod = "invalid" },
		func(v *p.SettlementQueryRequest) { v.Limit = 0 },
		func(v *p.SettlementQueryRequest) { v.Limit = 101 },
		func(v *p.SettlementQueryRequest) { v.ThroughPeriod = "2025-01" },
		func(v *p.SettlementQueryRequest) { v.AfterPeriod = "" },
		func(v *p.SettlementQueryRequest) { v.AfterSettlementID = "" },
	} {
		v := valid
		change(&v)
		if ValidSettlementQuery(v) {
			t.Fatal(i)
		}
	}

	for i, change := range []func(*p.SettlementQueryRequest){
		func(v *p.SettlementQueryRequest) { v.CurrencyCode = "USD" },
		func(v *p.SettlementQueryRequest) { v.FromPeriod = "2026-04" },
		func(v *p.SettlementQueryRequest) { v.ThroughPeriod = "2026-02" },
		func(v *p.SettlementQueryRequest) { v.AfterPeriod = "2026-02" },
		func(v *p.SettlementQueryRequest) { v.AfterSettlementID = settlement },
	} {
		v := valid
		change(&v)
		if validSettlement(v, settlementItem()) {
			t.Fatal(i)
		}
	}

	valid.AfterPeriod = "2026-04"
	if !validSettlement(valid, settlementItem()) {
		t.Fatal(valid)
	}
	for _, tc := range []struct{ prev, now, want int64 }{{0, 0, 0}, {0, 1, 20000}, {1, 3, 20000}, {3, 2, -3333}, {2000000000000000, 4000000000000000, 10000}} {
		if growth(tc.prev, tc.now) != tc.want {
			t.Fatal(tc)
		}
	}
	for _, tc := range [][2]string{{"x", "3"}, {"1", "x"}, {"2", "0"}, {"2", "1"}, {"2", "4"}, {"01", "2"}} {
		if validShare(tc[0], tc[1]) {
			t.Fatal(tc)
		}
	}
}
func TestSettlementValidation(t *testing.T) {
	valid := settlementItem()
	q := p.SettlementQueryRequest{Limit: 2}
	for i, change := range []func(*p.SettlementHistoryItem){
		func(v *p.SettlementHistoryItem) { v.CurrencyCode = "?" },
		func(v *p.SettlementHistoryItem) { v.FractionDigits = 0 },
		func(v *p.SettlementHistoryItem) { v.SettlementID = "" },
		func(v *p.SettlementHistoryItem) { v.Period = "" },
		func(v *p.SettlementHistoryItem) { v.Revision = 0 },
		func(v *p.SettlementHistoryItem) { v.SupersedesSettlementID = earlier },
		func(v *p.SettlementHistoryItem) { v.Revision = 2 },
		func(v *p.SettlementHistoryItem) { v.BeneficiaryType = "" },
		func(v *p.SettlementHistoryItem) { v.BeneficiaryID = "" },
		func(v *p.SettlementHistoryItem) { v.ShareNumerator = "" },
		func(v *p.SettlementHistoryItem) { v.ThroughLedgerIndex = 0 },
		func(v *p.SettlementHistoryItem) { v.ThroughAuditIndex = -1 },
		func(v *p.SettlementHistoryItem) { v.ThroughReviewIndex = -1 },
		func(v *p.SettlementHistoryItem) { v.ThroughEligibilityIndex = -1 },
		func(v *p.SettlementHistoryItem) { v.SourceFingerprint = "" },
		func(v *p.SettlementHistoryItem) { v.SettlementHash = "" },
		func(v *p.SettlementHistoryItem) { v.AcceptedAt = "" },
		func(v *p.SettlementHistoryItem) { v.NetworkPoolMinor = -1 },
		func(v *p.SettlementHistoryItem) { v.ValuationRulesetVersion = "" },
		func(v *p.SettlementHistoryItem) { v.ValuationIsNonBinding = false },
		func(v *p.SettlementHistoryItem) { v.NetworkPoolAllocationMinor = 1 },
		func(v *p.SettlementHistoryItem) { v.IndicativeValueAllocationMinor = 1 },
		func(v *p.SettlementHistoryItem) { v.BaseValuationMultiplierBasisPoints = 0 },
		func(v *p.SettlementHistoryItem) { v.BaseValuationMultiplierBasisPoints = 100001 },
		func(v *p.SettlementHistoryItem) { v.PriorGrowthBasisPoints = 1 },
		func(v *p.SettlementHistoryItem) { v.RecentGrowthBasisPoints = 1 },
		func(v *p.SettlementHistoryItem) { v.AccelerationBasisPoints = 1 },
		func(v *p.SettlementHistoryItem) { v.ValuationAdjustmentBasisPoints = 1 },
		func(v *p.SettlementHistoryItem) { v.EffectiveValuationMultiplierBasisPoints = 0 },
		func(v *p.SettlementHistoryItem) { v.TTMNetworkCommissionPoolMinor = 1 },
		func(v *p.SettlementHistoryItem) { v.IndicativeNetworkValueMinor = 1 },
	} {
		v := valid
		change(&v)
		if validSettlement(q, v) {
			t.Fatal(i)
		}
	}

	valid.Revision = 2
	valid.SupersedesSettlementID = earlier
	if !validSettlement(q, valid) {
		t.Fatal(valid)
	}
}
func TestSettlementPagination(t *testing.T) {
	a := settlementItem()
	b, c := a, a
	b.BeneficiaryID = "opg_1123456789abcdef0123456789abcdef"
	c.SettlementID = earlier
	q := p.SettlementQueryRequest{Limit: 2}
	page := func(items ...p.SettlementHistoryItem) bool {
		return validSettlementPage(q, p.SettlementQueryResponse{Items: items})
	}
	if !page(a, b) || page(a, a) || page(a, c) || page(p.SettlementHistoryItem{}) {
		t.Fatal("allocations")
	}
	b.ThroughLedgerIndex = 2
	if page(a, b) {
		t.Fatal("inconsistent metadata")
	}
	q.IncludeSuperseded = true
	if !page(c, a) || page(a, c) || page(c, a, func() p.SettlementHistoryItem { v := c; v.BeneficiaryID = b.BeneficiaryID; return v }()) {
		t.Fatal("ordering")
	}
	c.Period = "2026-02"
	if !page(a, c) || page(c, a) {
		t.Fatal("period")
	}
	q.Limit = 1
	if page(a, c) {
		t.Fatal("limit")
	}
	out := p.SettlementQueryResponse{Items: []p.SettlementHistoryItem{a}, NextAfterPeriod: a.Period, NextAfterSettlementID: a.SettlementID}
	if !validSettlementPage(q, out) {
		t.Fatal("next")
	}
	out.NextAfterSettlementID = earlier
	if validSettlementPage(q, out) {
		t.Fatal("wrong id")
	}
	out.NextAfterPeriod = ""
	if validSettlementPage(q, out) {
		t.Fatal("partial cursor")
	}
	q.Limit = 2
	if validSettlementPage(q, out) {
		t.Fatal("short page")
	}
}
func TestSettlementResponse(t *testing.T) {
	ctx := t.Context()
	n, s := registryNetwork(t)
	q := p.SettlementQueryRequest{Limit: 2}
	if _, err := n.Settlements(ctx, q); err == nil {
		t.Fatal("unavailable")
	}
	for i, change := range []func(*p.SettlementQueryResponse){
		nil, func(v *p.SettlementQueryResponse) { v.Items = nil }, func(v *p.SettlementQueryResponse) { v.ProtocolVersion = "" }, func(v *p.SettlementQueryResponse) { v.RegistryScope = "" }, func(v *p.SettlementQueryResponse) { v.DeploymentID = "" }, func(v *p.SettlementQueryResponse) { v.QueryID = "" }, func(v *p.SettlementQueryResponse) { v.QueryHash = "" }, func(v *p.SettlementQueryResponse) { v.ItemsHash = "" }, func(v *p.SettlementQueryResponse) { v.RegistryKeyID = "" }, func(v *p.SettlementQueryResponse) { v.RegistryPublicKey = "" }, func(v *p.SettlementQueryResponse) { v.GeneratedAt = "" }, func(v *p.SettlementQueryResponse) { v.Signature = "" }, func(v *p.SettlementQueryResponse) {
			v.NextAfterPeriod = "2026-02"
			v.Signature = s.Sign(p.SettlementQueryResponseMessage(*v))
		},
	} {
		n.http.Transport = testhttp.Handler(func(w http.ResponseWriter, r *http.Request) {
			var in p.SettlementQueryRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Fatal(err)
			}
			msg := p.CanonicalRequest("POST", p.SettlementQueryPath, p.Version, scope, depID, in.Timestamp, in.Nonce, in.QueryID, in.PayloadHash)
			out := p.SettlementQueryResponse{ProtocolVersion: p.Version, RegistryScope: scope, DeploymentID: depID, QueryID: in.QueryID, QueryHash: p.Digest(msg), RegistryKeyID: n.keyID(), RegistryPublicKey: s.PublicKey, GeneratedAt: stamp, Items: []p.SettlementHistoryItem{settlementItem()}}
			out.ItemsHash = p.SettlementHistoryItemsHash(out.Items)
			out.Signature = s.Sign(p.SettlementQueryResponseMessage(out))
			if change != nil {
				change(&out)
			}
			response(out)(w, r)
		})
		if got, err := n.Settlements(ctx, q); (err == nil) != (i == 0) || i == 0 && len(got.Items) != 1 || i > 0 && err != ErrProtocol {
			t.Fatal(i, err)
		}
	}
}
