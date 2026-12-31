package registry

import (
	"encoding/json"
	"fmt"
	"github.com/fssrepository/myscoutee-backend/go/internal/testhttp"
	"github.com/fssrepository/myscoutee-base/server/go/common/security/crypto"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"net/http"
	"strings"
	"testing"
)

const tokenID = "opt_0123456789abcdef0123456789abcdef"
const linkID = "opl_0123456789abcdef0123456789abcdef"
const actionID = "opa_0123456789abcdef0123456789abcdef"
const otherDep = "dep_1123456789abcdef0123456789abcdef"
const token = "sample-client-token"

func claimRequest() p.OperatorActionRequest {
	return p.OperatorActionRequest{Action: p.OperatorActionClaim, LegalName: "Company", RegistrationNumber: "reg", Jurisdiction: "SK", RegisteredAddress: "Street", Website: endpoint, VerificationContactName: "Name", VerificationContactRole: "Operator", VerificationContactEmail: "contact@example.test", AuthorityAttested: true}
}
func TestOperatorInput(t *testing.T) {
	for _, mail := range []string{"", "x@" + strings.Repeat("a", 254), strings.Repeat("a", 65) + "@host.test", "a b@host.test", ".a@host.test", "a.@host.test", "a..b@host.test", "x@-host.test", "a@localhost"} {
		if validContact(mail) {
			t.Fatal(mail)
		}
	}
	for _, url := range []string{"%", "https://" + strings.Repeat("s", 2048), "http://x", "https://", "https://u@x", "https://x#fragment"} {
		if secureURL(url) {
			t.Fatal(url)
		}
	}
	valid := claimRequest()
	for i, change := range []func(*p.OperatorActionRequest){
		func(v *p.OperatorActionRequest) { v.IdempotencyKey = "x" },
		func(v *p.OperatorActionRequest) { v.OperatorName = "x" },
		func(v *p.OperatorActionRequest) { v.LegalName = " " },
		func(v *p.OperatorActionRequest) { v.RegistrationNumber = "" },
		func(v *p.OperatorActionRequest) { v.Jurisdiction = "" },
		func(v *p.OperatorActionRequest) { v.RegisteredAddress = strings.Repeat("x", 501) },
		func(v *p.OperatorActionRequest) { v.Website = "" },
		func(v *p.OperatorActionRequest) { v.VerificationContactName = "" },
		func(v *p.OperatorActionRequest) { v.VerificationContactRole = "" },
		func(v *p.OperatorActionRequest) { v.VerificationContactEmail = "" },
		func(v *p.OperatorActionRequest) { v.AuthorityAttested = false },
		func(v *p.OperatorActionRequest) { v.OperatorAvatarURL = "bad" },
	} {
		v := valid
		change(&v)
		if normalizeAction(&v) != ErrInput {
			t.Fatal(i)
		}
	}

	for _, q := range []p.OperatorActionRequest{
		{}, {OperatorAvatarURL: endpoint}, {ClientToken: token}, {TokenTTLSeconds: 40}, {LinkID: linkID}, {TokenID: tokenID},
		{Action: p.OperatorActionRevokeClientToken}, {Action: p.OperatorActionRedeemClientToken}, {Action: p.OperatorActionRevokeGroupLink},
		{Action: p.OperatorActionIssueClientToken, TokenTTLSeconds: 59}, {Action: p.OperatorActionIssueClientToken, TokenTTLSeconds: 3601},
	} {
		if normalizeAction(&q) != ErrInput {
			t.Fatal(q)
		}
	}
	valid.OperatorAvatarURL = endpoint
	if normalizeAction(&valid) != nil {
		t.Fatal(valid)
	}
}
func signAction(server *Signer, e *journalEntry) {
	r := &e.Receipt
	r.AuditHash = p.Digest(p.OperatorAuditMessage(r.AuditIndex, r.ActionID, r.DeploymentID, r.SubjectDeploymentID, r.RelatedDeploymentID, r.Action, e.PayloadHash, r.AcceptedAt, r.ClaimState, r.GroupID, r.LinkID, r.TokenID, r.ClientTokenHash, r.SourceClaimActionID, r.SourcePrivateRecordHash, r.TokenExpiresAt, r.PreviousAuditHash))
	r.Signature = server.Sign(p.OperatorActionReceiptMessage(*r))
}
func actionEntry(n *Network, server *Signer, q p.OperatorActionRequest, index int64) journalEntry {
	q.ProtocolVersion = p.Version
	q.RegistryScope = scope
	q.DeploymentID = depID
	e := newJournalEntry(q)
	if q.ClientToken != "" {
		e.ClientTokenHash = crypto.SHA256([]byte(q.ClientToken))
	}
	e.PayloadHash = e.payload()
	if e.IdempotencyKey == "" {
		e.IdempotencyKey = fmt.Sprintf("action_%04d", index)
	}
	e.Timestamp, e.Nonce, e.Signature = n.signer.signedRequest(p.OperatorActionPath, scope, depID, e.IdempotencyKey, e.PayloadHash)
	r := p.OperatorActionReceipt{Action: e.Action, ActionID: fmt.Sprintf("opa_%032x", index), AuditIndex: index, PreviousAuditHash: hash, DeploymentID: depID, SubjectDeploymentID: depID, AcceptedAt: stamp, RegistryScope: scope, RegistryKeyID: n.keyID()}
	switch q.Action {
	case p.OperatorActionClaim:
		r.GroupID = groupID
		r.ClaimState = p.OperatorClaimStatePendingReview
	case p.OperatorActionIssueClientToken:
		r.TokenID = tokenID
		r.ClientTokenHash = crypto.SHA256([]byte(token))
		r.TokenExpiresAt = stamp
	case p.OperatorActionRedeemClientToken:
		r.ClientTokenHash = e.ClientTokenHash
		r.GroupID = groupID
		r.ClaimState = p.OperatorClaimStatePendingReview
		r.SourceClaimActionID = actionID
		r.SourcePrivateRecordHash = hash
		r.RelatedDeploymentID = otherDep
		r.TokenID = tokenID
	}
	e.Receipt = r
	signAction(server, &e)
	return e
}
func TestActionReceipts(t *testing.T) {
	n, server := registryNetwork(t)
	e := actionEntry(n, server, claimRequest(), 1)
	valid := e.Receipt
	if !n.verifyAction(&e, false, valid) {
		t.Fatal("valid claim")
	}
	for i, change := range []func(*p.OperatorActionReceipt){
		func(v *p.OperatorActionReceipt) { v.AuditIndex = 0 },
		func(v *p.OperatorActionReceipt) { v.PreviousAuditHash = "" },
		func(v *p.OperatorActionReceipt) { v.ActionID = "" },
		func(v *p.OperatorActionReceipt) { v.SubjectDeploymentID = "" },
		func(v *p.OperatorActionReceipt) { v.RelatedDeploymentID = "?" },
		func(v *p.OperatorActionReceipt) { v.AcceptedAt = "" },
		func(v *p.OperatorActionReceipt) { v.DeploymentID = "" },
		func(v *p.OperatorActionReceipt) { v.Action = "" },
		func(v *p.OperatorActionReceipt) { v.RegistryScope = "" },
		func(v *p.OperatorActionReceipt) { v.RegistryKeyID = "" },
		func(v *p.OperatorActionReceipt) { v.GroupID = "?" },
		func(v *p.OperatorActionReceipt) { v.LinkID = "?" },
		func(v *p.OperatorActionReceipt) { v.TokenID = "?" },
		func(v *p.OperatorActionReceipt) { v.TokenExpiresAt = "?" },
		func(v *p.OperatorActionReceipt) { v.ClientTokenHash = "?" },
		func(v *p.OperatorActionReceipt) { v.ClaimState = "\n" },
		func(v *p.OperatorActionReceipt) { v.SourceClaimActionID = actionID },
		func(v *p.OperatorActionReceipt) { v.SourcePrivateRecordHash = hash },
		func(v *p.OperatorActionReceipt) { v.ClaimState = "" },
		func(v *p.OperatorActionReceipt) { v.GroupID = "" },
		func(v *p.OperatorActionReceipt) { v.AuditHash = "" },
		func(v *p.OperatorActionReceipt) { v.Signature = "" },
		func(v *p.OperatorActionReceipt) { v.Signature = server.Sign(nil) },
		func(v *p.OperatorActionReceipt) { v.ClientToken = token },
	} {
		v := valid
		change(&v)
		if n.verifyAction(&e, false, v) {
			t.Fatal(i)
		}
	}

	e = actionEntry(n, server, p.OperatorActionRequest{Action: p.OperatorActionDeactivateDeployment}, 2)
	e.Receipt.GroupID = groupID
	signAction(server, &e)
	if n.verifyEntry(&e) {
		t.Fatal("active group")
	}
	e = actionEntry(n, server, p.OperatorActionRequest{Action: p.OperatorActionRedeemClientToken, ClientToken: token}, 3)
	valid = e.Receipt
	if !n.verifyEntry(&e) {
		t.Fatal("token claim")
	}
	for i, change := range []func(*p.OperatorActionReceipt){
		func(v *p.OperatorActionReceipt) { v.SourceClaimActionID = "" },
		func(v *p.OperatorActionReceipt) { v.SourcePrivateRecordHash = "" },
		func(v *p.OperatorActionReceipt) { v.GroupID = "" },
		func(v *p.OperatorActionReceipt) { v.RelatedDeploymentID = "" },
		func(v *p.OperatorActionReceipt) { v.SubjectDeploymentID = otherDep },
		func(v *p.OperatorActionReceipt) { v.TokenID = "" },
		func(v *p.OperatorActionReceipt) { v.LinkID = linkID },
		func(v *p.OperatorActionReceipt) { v.ClientTokenHash = hash },
	} {
		v := valid
		change(&v)
		q := e
		q.Receipt = v
		signAction(server, &q)
		if n.verifyAction(&e, false, q.Receipt) {
			t.Fatal(i)
		}
	}

	e = actionEntry(n, server, p.OperatorActionRequest{Action: p.OperatorActionIssueClientToken}, 4)
	valid = e.Receipt
	if !n.verifyEntry(&e) {
		t.Fatal("duplicate issue")
	}
	for i, change := range []func(*p.OperatorActionReceipt){
		func(v *p.OperatorActionReceipt) { v.TokenID = "" },
		func(v *p.OperatorActionReceipt) { v.TokenExpiresAt = "" },
		func(v *p.OperatorActionReceipt) { v.ClientTokenHash = "" },
		func(v *p.OperatorActionReceipt) { v.ClientToken = "short" },
		func(v *p.OperatorActionReceipt) { v.ClientToken = "other-token" },
	} {
		v := valid
		change(&v)
		q := e
		q.Receipt = v
		signAction(server, &q)
		if n.verifyAction(&e, false, q.Receipt) {
			t.Fatal(i)
		}
	}

}
func actionHandler(t *testing.T, n *Network, server *Signer, index int64) testhttp.Handler {
	return func(w http.ResponseWriter, r *http.Request) {
		var q p.OperatorActionRequest
		if r.URL.Path != p.OperatorActionPath || json.NewDecoder(r.Body).Decode(&q) != nil {
			t.Fatal(r.URL.Path)
		}
		e := actionEntry(n, server, q, index)
		if e.PayloadHash != q.PayloadHash || q.Signature == "" || q.IdempotencyKey == "" {
			t.Fatal("incomplete request")
		}
		if q.Action == p.OperatorActionIssueClientToken {
			if q.TokenTTLSeconds != 300 {
				t.Fatal(q.TokenTTLSeconds)
			}
			e.Receipt.ClientToken = token
		}
		response(actionResponse{p.Version, scope, new(false), e.Receipt})(w, r)
	}
}
func TestOperatorActions(t *testing.T) {
	n, server := registryNetwork(t)
	ctx := t.Context()
	if _, err := n.Apply(ctx, p.OperatorActionRequest{}); err != ErrInput {
		t.Fatal(err)
	}
	q := claimRequest()
	if _, err := n.Apply(ctx, q); err == nil {
		t.Fatal("http")
	}
	for _, out := range []actionResponse{{}, {Version: p.Version}, {Version: p.Version, Scope: scope}, {Version: p.Version, Scope: scope, Duplicate: new(true)}} {
		n.http.Transport = response(out)
		if _, err := n.Apply(ctx, q); err != ErrProtocol {
			t.Fatal(err)
		}
	}
	for i, req := range []p.OperatorActionRequest{q, {Action: p.OperatorActionWithdrawClaim}, {Action: p.OperatorActionIssueClientToken}, {Action: p.OperatorActionRedeemClientToken, ClientToken: token}, {Action: p.OperatorActionRevokeGroupLink, LinkID: linkID}, {Action: p.OperatorActionRevokeClientToken, TokenID: tokenID}, {Action: p.OperatorActionDeactivateDeployment}, {Action: p.OperatorActionReactivateDeployment}} {
		n.http.Transport = actionHandler(t, n, server, int64(i+1))
		out, err := n.Apply(ctx, req)
		if err != nil || out.Receipt.ClientToken != "" || (out.ClientToken == token) != (i == 2) {
			t.Fatal(i, err)
		}
		if i != 2 {
			retry, err := n.Apply(ctx, req)
			if err != nil || retry.IdempotencyKey != out.IdempotencyKey {
				t.Fatal(i, err, retry)
			}
		}
	}
	q.IdempotencyKey = "explicit-key"
	if _, err := n.Apply(ctx, q); err != ErrState {
		t.Fatal("receipt collision", err)
	}
}
