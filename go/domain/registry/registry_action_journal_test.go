package registry

import (
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"os"
	"path/filepath"
	"testing"
)

func actionFile(n *Network, e journalEntry) string {
	return filepath.Join(n.store.dir, "receipts", "operator-action-"+e.Receipt.ActionID+".json")
}
func TestActionJournal(t *testing.T) {
	n, server := registryNetwork(t)
	valid := actionEntry(n, server, claimRequest(), 1)
	for i, change := range []func(*journalEntry){
		func(v *journalEntry) { v.Schema = 0 },
		func(v *journalEntry) { v.ProtocolVersion = "" },
		func(v *journalEntry) { v.RegistryScope = "" },
		func(v *journalEntry) { v.DeploymentID = "" },
		func(v *journalEntry) { v.Timestamp = "" },
		func(v *journalEntry) { v.Nonce = "" },
		func(v *journalEntry) { v.IdempotencyKey = "" },
		func(v *journalEntry) { v.ClientTokenHash = "bad" },
		func(v *journalEntry) { v.PayloadHash = "" },
		func(v *journalEntry) { v.Signature = "" },
		func(v *journalEntry) { v.Signature = server.Sign(nil) },
	} {
		v := valid
		change(&v)
		if n.verifyEntry(&v) {
			t.Fatal(i)
		}
	}

	dir := filepath.Join(n.store.dir, "receipts")
	if _, err := n.readEntry(dir, "gone"); err != ErrState {
		t.Fatal(err)
	}
	putFile(t, filepath.Join(dir, "other"), nil)
	putFile(t, filepath.Join(dir, "operator-action-draft"), nil)
	if v, err := n.journal(); err != nil || len(v) != 0 {
		t.Fatal(err)
	}
	path := actionFile(n, valid)
	putFile(t, path, nil)
	if n.saveEntry(valid) != ErrState {
		t.Fatal("corrupt")
	}
	if _, err := n.Apply(t.Context(), claimRequest()); err != ErrState {
		t.Fatal(err)
	}
	invalid := valid
	invalid.Signature = ""
	if writeStored(path, invalid, true) != nil || n.saveEntry(valid) != ErrState {
		t.Fatal("invalid signature")
	}
	if _, err := n.journal(); err != ErrState {
		t.Fatal(err)
	}
	if writeStored(path, valid, true) != nil || os.Rename(path, filepath.Join(dir, "operator-action-other.json")) != nil {
		t.Fatal("rename")
	}
	if _, err := n.journal(); err != ErrState {
		t.Fatal(err)
	}
	n.store.dir = path
	if _, err := n.journal(); err != ErrState {
		t.Fatal(err)
	}
}
func TestJournalBoundaries(t *testing.T) {
	n, server := registryNetwork(t)
	if _, err := n.actionKey(p.OperatorActionRequest{}, ""); err != ErrInput {
		t.Fatal(err)
	}
	for i, q := range []p.OperatorActionRequest{
		{Action: p.OperatorActionWithdrawClaim}, {Action: p.OperatorActionIssueClientToken}, claimRequest(), {Action: p.OperatorActionWithdrawClaim}, {Action: p.OperatorActionDeactivateDeployment}, {Action: p.OperatorActionRevokeClientToken, TokenID: tokenID},
	} {
		e := actionEntry(n, server, q, int64(i+1))
		if err := n.saveEntry(e); err != nil {
			t.Fatal(err)
		}
		for _, a := range []string{p.OperatorActionWithdrawClaim, p.OperatorActionClaim, p.OperatorActionDeactivateDeployment, p.OperatorActionRevokeClientToken} {
			key, err := n.actionKey(p.OperatorActionRequest{Action: a, ProtocolVersion: p.Version, DeploymentID: depID, RegistryScope: scope, PayloadHash: hash, TokenID: tokenID}, "")
			if err != nil || key == e.IdempotencyKey || !tokenPattern.MatchString(key) {
				t.Fatal(i, key, err)
			}
		}
	}
}
