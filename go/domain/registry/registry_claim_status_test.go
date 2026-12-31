package registry

import (
	"github.com/fssrepository/myscoutee-backend/go/internal/testhttp"
	"github.com/fssrepository/myscoutee-base/server/go/common/security/crypto"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const reviewID = "opr_0123456789abcdef0123456789abcdef"
const eligibilityID = "ope_0123456789abcdef0123456789abcdef"

func claimReceipt(e journalEntry) p.OperatorClaimStatusReceipt {
	r := e.Receipt
	return p.OperatorClaimStatusReceipt{DeploymentID: depID, RegistryScope: scope, RegistryKeyID: r.RegistryKeyID, ClaimActionID: r.ActionID, ClaimAuditIndex: r.AuditIndex, ClaimAuditHash: r.AuditHash, GroupID: r.GroupID, LegalName: "Company", VerificationStatus: "PENDING_REVIEW", SubmittedAt: stamp, ReviewHash: p.ZeroHash, EligibilityHash: p.ZeroHash, EligibilityStatus: "inactive"}
}
func approveReceipt(v *p.OperatorClaimStatusReceipt) {
	v.ReviewID = reviewID
	v.ReviewIndex = 1
	v.ReviewHash = hash
	v.VerificationStatus = "APPROVED"
	v.ApprovedAt = stamp
	v.EligibilityStatus = "active"
}
func statusResponse(s *Signer, v p.OperatorClaimStatusReceipt) p.OperatorClaimStatusResponse {
	v.Signature = s.Sign(p.OperatorClaimStatusReceiptMessage(v))
	return p.OperatorClaimStatusResponse{ProtocolVersion: p.Version, RegistryScope: scope, Status: v}
}
func TestClaimReceipt(t *testing.T) {
	n, s := registryNetwork(t)
	e := actionEntry(n, s, claimRequest(), 1)
	valid := claimReceipt(e)
	verify := func(v p.OperatorClaimStatusReceipt, claim *journalEntry) bool {
		v = statusResponse(s, v).Status
		return n.verifyStatus(&v, claim, false)
	}
	if !verify(valid, &e) || verify(valid, nil) || verify(valid, &journalEntry{}) {
		t.Fatal("pending")
	}
	for i, change := range []func(*p.OperatorClaimStatusReceipt){
		func(v *p.OperatorClaimStatusReceipt) { v.DeploymentID = "" },
		func(v *p.OperatorClaimStatusReceipt) { v.RegistryScope = "" },
		func(v *p.OperatorClaimStatusReceipt) { v.RegistryKeyID = "" },
		func(v *p.OperatorClaimStatusReceipt) { v.ClaimActionID = "" },
		func(v *p.OperatorClaimStatusReceipt) { v.ClaimAuditIndex = 0 },
		func(v *p.OperatorClaimStatusReceipt) { v.ClaimAuditHash = "" },
		func(v *p.OperatorClaimStatusReceipt) { v.GroupID = "" },
		func(v *p.OperatorClaimStatusReceipt) { v.LegalName = "" },
		func(v *p.OperatorClaimStatusReceipt) { v.LegalName = strings.Repeat("x", 161) },
		func(v *p.OperatorClaimStatusReceipt) { v.SubmittedAt = "" },
		func(v *p.OperatorClaimStatusReceipt) { v.ReviewHash = hash },
		func(v *p.OperatorClaimStatusReceipt) { v.ReviewID = reviewID },
		func(v *p.OperatorClaimStatusReceipt) { v.ApprovedAt = stamp },
		func(v *p.OperatorClaimStatusReceipt) { v.VerificationStatus = "APPROVED" },
		func(v *p.OperatorClaimStatusReceipt) { v.VerificationStatus = "REJECTED" },
		func(v *p.OperatorClaimStatusReceipt) { v.VerificationStatus = "other" },
		func(v *p.OperatorClaimStatusReceipt) { v.ClaimActionID = actionID },
		func(v *p.OperatorClaimStatusReceipt) { v.ClaimAuditIndex = 2 },
		func(v *p.OperatorClaimStatusReceipt) { v.ClaimAuditHash = hash },
		func(v *p.OperatorClaimStatusReceipt) { v.GroupID = "opg_1123456789abcdef0123456789abcdef" },
		func(v *p.OperatorClaimStatusReceipt) { v.LegalName = "Different" },
		func(v *p.OperatorClaimStatusReceipt) { v.SubmittedAt = "2026-03-01T10:00:00Z" },
		func(v *p.OperatorClaimStatusReceipt) { v.EligibilityHash = hash },
		func(v *p.OperatorClaimStatusReceipt) { v.EligibilityID = eligibilityID },
		func(v *p.OperatorClaimStatusReceipt) { v.EligibilityStatus = "active" },
	} {
		v := valid
		change(&v)
		if verify(v, &e) {
			t.Fatal(i)
		}
	}

	valid.VerificationStatus = "WITHDRAWN"
	if !verify(valid, nil) || n.verifyStatus(&valid, nil, true) {
		t.Fatal("no local claim")
	}
	valid.EligibilityStatus = "active"
	if verify(valid, nil) {
		t.Fatal("active withdrawn")
	}
	approveReceipt(&valid)
	if !verify(valid, &e) {
		t.Fatal("approved")
	}
	for i, change := range []func(*p.OperatorClaimStatusReceipt){
		func(v *p.OperatorClaimStatusReceipt) { v.ReviewID = "bad" },
		func(v *p.OperatorClaimStatusReceipt) { v.ApprovedAt = "?" },
		func(v *p.OperatorClaimStatusReceipt) { v.VerificationStatus = "REJECTED" },
		func(v *p.OperatorClaimStatusReceipt) { v.VerificationStatus = "PENDING_REVIEW" },
		func(v *p.OperatorClaimStatusReceipt) { v.EligibilityStatus = "suspended" },
		func(v *p.OperatorClaimStatusReceipt) { v.EligibilityStatus = "inactive" },
		func(v *p.OperatorClaimStatusReceipt) {
			v.EligibilityIndex = 1
			v.EligibilityHash = hash
			v.EligibilityID = "bad"
		},
	} {
		v := valid
		change(&v)
		if verify(v, &e) {
			t.Fatal(i)
		}
	}

	valid.EligibilityIndex = 1
	valid.EligibilityHash = hash
	valid.EligibilityID = eligibilityID
	valid.EligibilityStatus = "suspended"
	if !verify(valid, &e) {
		t.Fatal("suspended")
	}
	valid.VerificationStatus = "REJECTED"
	valid.ApprovedAt = ""
	valid.EligibilityStatus = "inactive"
	if !verify(valid, &e) {
		t.Fatal("rejected")
	}
}
func TestLegacyStatus(t *testing.T) {
	n, s := registryNetwork(t)
	e := actionEntry(n, s, claimRequest(), 1)
	valid := claimReceipt(e)
	valid.EligibilityStatus = ""
	valid.EligibilityHash = ""
	msg, err := crypto.Canonical(true, "myscoutee-registry-operator-claim-status-receipt-v1", depID, valid.ClaimActionID, "1", valid.ClaimAuditHash, groupID, "Company", "PENDING_REVIEW", stamp, "", "0", p.ZeroHash, "", scope, n.keyID())
	if err != nil {
		t.Fatal(err)
	}
	valid.Signature = s.Sign(msg)
	if !n.verifyStatus(&valid, &e, true) {
		t.Fatal("v1")
	}
	for i, change := range []func(*p.OperatorClaimStatusReceipt){
		func(v *p.OperatorClaimStatusReceipt) { v.EligibilityStatus = "inactive" },
		func(v *p.OperatorClaimStatusReceipt) { v.EligibilityID = eligibilityID },
		func(v *p.OperatorClaimStatusReceipt) { v.EligibilityIndex = 1 },
		func(v *p.OperatorClaimStatusReceipt) { v.EligibilityHash = hash },
		func(v *p.OperatorClaimStatusReceipt) { v.Signature = "" },
	} {
		v := valid
		change(&v)
		if n.verifyStatus(&v, &e, true) {
			t.Fatal(i)
		}
	}

	n.state.Scope = "invalid\n"
	valid.RegistryScope = n.state.Scope
	if n.verifyStatus(&valid, &e, true) {
		t.Fatal("noncanonical scope")
	}
}
func TestClaimProgress(t *testing.T) {
	n, s := registryNetwork(t)
	valid := claimReceipt(actionEntry(n, s, claimRequest(), 1))
	approveReceipt(&valid)
	valid.EligibilityIndex = 2
	valid.EligibilityID = eligibilityID
	valid.EligibilityHash = hash
	for i, change := range []func(*p.OperatorClaimStatusReceipt){
		func(v *p.OperatorClaimStatusReceipt) { v.ClaimActionID = actionID },
		func(v *p.OperatorClaimStatusReceipt) { v.ClaimAuditIndex = 2 },
		func(v *p.OperatorClaimStatusReceipt) { v.ClaimAuditHash = hash },
		func(v *p.OperatorClaimStatusReceipt) { v.VerificationStatus = "PENDING_REVIEW" },
		func(v *p.OperatorClaimStatusReceipt) { v.ReviewID = "" },
		func(v *p.OperatorClaimStatusReceipt) { v.ReviewIndex++ },
		func(v *p.OperatorClaimStatusReceipt) { v.ReviewHash = "" },
		func(v *p.OperatorClaimStatusReceipt) { v.ApprovedAt = "" },
		func(v *p.OperatorClaimStatusReceipt) { v.EligibilityIndex-- },
		func(v *p.OperatorClaimStatusReceipt) { v.EligibilityID = "" },
		func(v *p.OperatorClaimStatusReceipt) { v.EligibilityHash = "" },
		func(v *p.OperatorClaimStatusReceipt) { v.EligibilityStatus = "suspended" },
	} {
		v := valid
		change(&v)
		if newerClaim(&valid, &v) {
			t.Fatal(i)
		}
	}

	for i, change := range []func(*p.OperatorClaimStatusReceipt){
		func(v *p.OperatorClaimStatusReceipt) { v.ClaimActionID = actionID; v.ClaimAuditIndex++ },
		func(v *p.OperatorClaimStatusReceipt) { v.EligibilityIndex++; v.EligibilityStatus = "suspended" },
		func(v *p.OperatorClaimStatusReceipt) {
			v.VerificationStatus = "WITHDRAWN"
			v.EligibilityStatus = "inactive"
		},
	} {
		v := valid
		change(&v)
		if !newerClaim(&valid, &v) {
			t.Fatal(i)
		}
	}

	valid.VerificationStatus = "WITHDRAWN"
	valid.ReviewID = ""
	other := valid
	other.ReviewID = reviewID
	if newerClaim(&valid, &other) || !newerClaim(&valid, &valid) {
		t.Fatal("withdrawn")
	}
	valid.EligibilityStatus = ""
	other = valid
	other.EligibilityIndex = 0
	if !newerClaim(&valid, &other) {
		t.Fatal("legacy upgrade")
	}
}

func missingStatus(code string) testhttp.Handler {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		response(map[string]any{"error": map[string]string{"code": code}})(w, r)
	}
}
func saveAction(t *testing.T, n *Network, e journalEntry) {
	t.Helper()
	if err := n.saveEntry(e); err != nil {
		t.Fatal(err)
	}
}
func TestClaimStatus(t *testing.T) {
	n, s := registryNetwork(t)
	ctx := t.Context()
	n.Config.BaseURL = "%"
	if _, err := n.ClaimStatus(ctx); err == nil {
		t.Fatal("bad base URL")
	}
	n.Config.BaseURL = endpoint
	if _, err := n.ClaimStatus(ctx); err == nil {
		t.Fatal("offline")
	}
	n.http.Transport = missingStatus("operator_claim_not_found")
	if st, err := n.ClaimStatus(ctx); err != nil || st.Status != "NOT_SUBMITTED" {
		t.Fatal(st, err)
	}
	n.http.Transport = missingStatus("other")
	if _, err := n.ClaimStatus(ctx); err == nil {
		t.Fatal("unexpected code")
	}
	e := actionEntry(n, s, claimRequest(), 1)
	v := claimReceipt(e)
	v.VerificationStatus = "WITHDRAWN"
	n.http.Transport = response(statusResponse(s, v))
	if st, err := n.ClaimStatus(ctx); err != nil || st.Claimed {
		t.Fatal(st, err)
	}
	saveAction(t, n, e)
	n.http.Transport = missingStatus("operator_claim_not_found")
	if _, err := n.ClaimStatus(ctx); err == nil {
		t.Fatal("missing submitted claim")
	}
	n.http.Transport = missingStatus("not_found")
	if st, err := n.ClaimStatus(ctx); err != nil || st.Capability != "BACKEND_UNAVAILABLE" || st.Status != "PENDING_REVIEW" {
		t.Fatal(st, err)
	}
	v = claimReceipt(e)
	valid := statusResponse(s, v)
	for i, change := range []func(*p.OperatorClaimStatusResponse){
		func(v *p.OperatorClaimStatusResponse) { v.ProtocolVersion = "" },
		func(v *p.OperatorClaimStatusResponse) { v.RegistryScope = "" },
		func(v *p.OperatorClaimStatusResponse) { v.Status.Signature = "" },
	} {
		v := valid
		change(&v)
		n.http.Transport = response(v)
		if _, err := n.ClaimStatus(ctx); err != ErrProtocol {
			t.Fatal(i, err)
		}
	}

	n.http.Transport = response(valid)
	for range 2 {
		if st, err := n.ClaimStatus(ctx); err != nil || st.Eligibility != "inactive" || st.Group != groupID {
			t.Fatal(st, err)
		}
	}
	approveReceipt(&v)
	n.http.Transport = response(statusResponse(s, v))
	if st, err := n.ClaimStatus(ctx); err != nil || st.Status != "APPROVED" {
		t.Fatal(st, err)
	}
	n.http.Transport = response(valid)
	if _, err := n.ClaimStatus(ctx); err != ErrProtocol {
		t.Fatal("stale", err)
	}
	saveAction(t, n, actionEntry(n, s, p.OperatorActionRequest{Action: p.OperatorActionWithdrawClaim}, 2))
	n.http.Transport = response(statusResponse(s, v))
	if _, err := n.ClaimStatus(ctx); err != ErrProtocol {
		t.Fatal("still active", err)
	}
	v.VerificationStatus = "WITHDRAWN"
	v.EligibilityStatus = "inactive"
	n.http.Transport = response(statusResponse(s, v))
	if st, err := n.ClaimStatus(ctx); err != nil || st.Claimed || st.Group != "" || st.Status != "WITHDRAWN" {
		t.Fatal(st, err)
	}
}
func TestStoredClaimErrors(t *testing.T) {
	n, s := registryNetwork(t)
	e := actionEntry(n, s, claimRequest(), 1)
	saveAction(t, n, e)
	v := statusResponse(s, claimReceipt(e))
	file := filepath.Join(n.store.dir, "receipts", "operator-claim-status.json")
	check := func() {
		t.Helper()
		if _, err := n.ClaimStatus(t.Context()); err != ErrState {
			t.Fatal(err)
		}
	}
	n.http.Transport = testhttp.Handler(func(w http.ResponseWriter, r *http.Request) {
		if err := os.Mkdir(file, 0700); err != nil {
			t.Fatal(err)
		}
		response(v)(w, r)
	})
	check()
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	for _, x := range []claimEvidence{{3, v.Status}, {1, v.Status}, {2, p.OperatorClaimStatusReceipt{}}} {
		if err := writeStored(file, x, true); err != nil {
			t.Fatal(err)
		}
		check()
	}
	putFile(t, file, []byte("?"))
	check()
	putFile(t, actionFile(n, e), []byte("?"))
	check()
}
func TestClaimLinks(t *testing.T) {
	n, s := registryNetwork(t)
	ctx := t.Context()
	n.http.Transport = missingStatus("not_found")
	saveAction(t, n, actionEntry(n, s, p.OperatorActionRequest{Action: p.OperatorActionClaim, OperatorName: "Original"}, 1))
	redeem := p.OperatorActionRequest{Action: p.OperatorActionRedeemClientToken, ClientToken: token}
	e := actionEntry(n, s, redeem, 2)
	e.Receipt.LinkID = linkID
	e.Receipt.SourceClaimActionID = ""
	e.Receipt.SourcePrivateRecordHash = ""
	signAction(s, &e)
	saveAction(t, n, e)
	revoke := p.OperatorActionRequest{Action: p.OperatorActionRevokeGroupLink, LinkID: linkID}
	e = actionEntry(n, s, revoke, 3)
	e.Receipt.SubjectDeploymentID = otherDep
	signAction(s, &e)
	saveAction(t, n, e)
	if st, err := n.ClaimStatus(ctx); err != nil || st.Link != linkID || st.Status != "VERIFIED" {
		t.Fatal(st, err)
	}
	saveAction(t, n, actionEntry(n, s, revoke, 4))
	if st, err := n.ClaimStatus(ctx); err != nil || st.Link != "" || st.Group != groupID {
		t.Fatal(st, err)
	}
	saveAction(t, n, actionEntry(n, s, p.OperatorActionRequest{Action: p.OperatorActionDeactivateDeployment}, 5))
	e = actionEntry(n, s, redeem, 6)
	saveAction(t, n, e)
	n.http.Transport = response(statusResponse(s, claimReceipt(e)))
	if st, err := n.ClaimStatus(ctx); err != nil || st.LegalName != "Company" || st.Status != "PENDING_REVIEW" {
		t.Fatal(st, err)
	}
}
func TestNewClaimDoesNotInheritPreviousApproval(t *testing.T) {
	n, server := registryNetwork(t)
	first := actionEntry(n, server, claimRequest(), 1)
	saveAction(t, n, first)
	v := claimReceipt(first)
	approveReceipt(&v)
	n.http.Transport = response(statusResponse(server, v))
	if st, err := n.ClaimStatus(t.Context()); err != nil || st.Status != "APPROVED" {
		t.Fatal(st, err)
	}
	saveAction(t, n, actionEntry(n, server, p.OperatorActionRequest{Action: p.OperatorActionWithdrawClaim}, 2))
	next := claimRequest()
	next.LegalName = "Second company"
	second := actionEntry(n, server, next, 3)
	saveAction(t, n, second)
	n.http.Transport = missingStatus("not_found")
	if st, err := n.ClaimStatus(t.Context()); err != nil || st.Name != next.LegalName || st.Status != "PENDING_REVIEW" || st.Eligibility == "active" {
		t.Fatal(st, err)
	}
	v = claimReceipt(second)
	v.LegalName = next.LegalName
	n.http.Transport = response(statusResponse(server, v))
	if st, err := n.ClaimStatus(t.Context()); err != nil || st.Name != next.LegalName || st.Eligibility != "inactive" {
		t.Fatal(st, err)
	}
}
func TestClaimedRows(t *testing.T) {
	n, s := registryNetwork(t)
	ctx := t.Context()
	if _, _, err := n.ClaimedRows(ctx, "", ""); err != ErrProtocol {
		t.Fatal(err)
	}
	if _, _, err := n.ClaimedRows(ctx, groupID, ""); err == nil {
		t.Fatal("offline")
	}
	row := p.LeaderboardRowDto{RowID: "row", View: "claimed", Label: "Operator", ClaimState: "claimed", EligibilityStatus: "active", WeightNumerator: "1", WeightDenominator: "2", ShareNumerator: "1", ShareDenominator: "2", DeploymentCount: 2, GroupID: groupID}
	other := row
	other.GroupID = "opg_1123456789abcdef0123456789abcdef"
	other.RowID = "other"
	cursor := boardValue(t, s, boardCursor())
	snap := boardSnapshot(s)
	page := func(items []p.LeaderboardRowDto, next string) testhttp.Handler {
		return response(map[string]any{"view": "claimed", "snapshot": snap, "next_cursor": next, "items": items})
	}
	n.http.Transport = testhttp.Handler(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("limit") != "100" {
			t.Fatal(r.URL)
		}
		if r.URL.Query().Get("cursor") == cursor {
			page([]p.LeaderboardRowDto{other}, "")(w, r)
		} else {
			page([]p.LeaderboardRowDto{row}, cursor)(w, r)
		}
	})
	if a, b, err := n.ClaimedRows(ctx, groupID, other.GroupID); err != nil || a.GroupID != groupID || b.GroupID != other.GroupID {
		t.Fatal(a, b, err)
	}
	if a, b, err := n.ClaimedRows(ctx, groupID, groupID); err != nil || a.GroupID != groupID || b != nil {
		t.Fatal(a, b, err)
	}
	if a, b, err := n.ClaimedRows(ctx, "absent", ""); err != nil || a != nil || b != nil {
		t.Fatal(a, b, err)
	}
	n.http.Transport = page([]p.LeaderboardRowDto{row}, "")
	if a, b, err := n.ClaimedRows(ctx, "absent", other.GroupID); err != nil || a != nil || b != nil {
		t.Fatal(a, b, err)
	}
	n.http.Transport = page([]p.LeaderboardRowDto{}, cursor)
	if _, _, err := n.ClaimedRows(ctx, groupID, ""); err != ErrProtocol {
		t.Fatal(err)
	}
}
