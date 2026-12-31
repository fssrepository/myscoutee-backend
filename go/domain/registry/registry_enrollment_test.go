package registry

import (
	"crypto/ed25519"
	"encoding/json"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func registration(server, node *Signer) registrationReceipt {
	r := p.RegistrationResponse{ProtocolVersion: p.Version, RegistryScope: scope, DeploymentID: depID, RegisteredAt: stamp, PublicKeyFingerprint: node.Fingerprint, RegistryKeyID: keyID(server), RegistryPublicKey: server.PublicKey}
	r.ReceiptSignature = server.Sign(p.RegistrationReceipt(p.Version, scope, depID, node.Fingerprint, stamp, r.RegistryKeyID))
	return registrationReceipt{r}
}
func installation(server *Signer, q p.BatchRequest) batchReceipt {
	b := batchReceipt{p.BatchResponse{ProtocolVersion: p.Version, RegistryScope: scope, BatchID: batchID, DeploymentID: depID, IdempotencyKey: q.IdempotencyKey}}
	r := p.MAUReceipt{RegistryScope: scope, RegistryKeyID: keyID(server), RegistryPublicKey: server.PublicKey, LedgerIndex: 1, Kind: q.Kind, Period: q.Period, RulesetVersion: q.RulesetVersion, BatchHash: q.PayloadHash, PreviousEntryHash: hash, AcceptedAt: stamp, CheckpointDate: stamp[:10]}
	r.EntryHash = p.Digest(p.LedgerEntryMessage(p.LedgerEntry{ProtocolVersion: p.Version, RegistryScope: scope, LedgerIndex: 1, EntryType: p.InstallationEntryType, DeploymentID: depID, BatchID: batchID, Kind: q.Kind, Period: q.Period, RulesetVersion: q.RulesetVersion, BatchHash: r.BatchHash, PreviousEntryHash: hash, AcceptedAt: stamp}))
	r.Signature = server.Sign(p.MAUReceiptMessage(p.Version, scope, batchID, depID, 1, r.EntryHash, hash, r.BatchHash, r.Kind, r.Period, r.RulesetVersion, 0, stamp, r.CheckpointDate, r.RegistryKeyID))
	b.Receipt = r
	return b
}
func registryNetwork(t *testing.T) (*Network, *Signer) {
	t.Helper()
	server, node := testSigner(t), testSigner(t)
	c := nodeConfig(t)
	c.ExpectedFingerprint = server.Fingerprint
	store, err := openStore(c.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	s := &localState{Schema: 1, Version: p.Version, Scope: scope, DeploymentID: depID, RegistrationKey: "register", InstallationKey: "installation", Fingerprint: node.Fingerprint, TrustedFingerprint: server.Fingerprint, SoftwareVersion: "1", Period: stamp[:7], UpdatedAt: stamp, Registration: &registrationState{registration(server, node)}}
	return &Network{offlineClient(t, c, response(nil)), trustedDeployment{s, node, server.key.Public().(ed25519.PublicKey), store}}, server
}
func TestRegistrationReceipt(t *testing.T) {
	n, server := registryNetwork(t)
	valid := n.state.Registration.Receipt
	for i, change := range []func(*registrationReceipt){
		func(v *registrationReceipt) { v.RegisteredAt = "bad" },
		func(v *registrationReceipt) { v.ProtocolVersion = "" },
		func(v *registrationReceipt) { v.RegistryScope = "" },
		func(v *registrationReceipt) { v.DeploymentID = "" },
		func(v *registrationReceipt) { v.PublicKeyFingerprint = "" },
		func(v *registrationReceipt) { v.RegistryPublicKey = "" },
		func(v *registrationReceipt) { v.RegistryKeyID = "" },
		func(v *registrationReceipt) { v.ReceiptSignature = "" },
		func(v *registrationReceipt) { v.ReceiptSignature = server.Sign(nil) },
	} {
		v := valid
		change(&v)
		if _, _, err := n.state.verifyRegistration(n.Config, v); err == nil {
			t.Fatal(i)
		}
	}

	for _, tc := range []struct {
		expected, trusted string
		first, ok         bool
	}{
		{hash, "", false, false}, {"", hash, false, false}, {"", "", false, false}, {"", "", true, true}, {"", server.Fingerprint, false, true}, {server.Fingerprint, "", false, true},
	} {
		n.Config.ExpectedFingerprint = tc.expected
		n.Config.TrustOnFirstUse = tc.first
		n.state.TrustedFingerprint = tc.trusted
		if _, fp, err := n.state.verifyRegistration(n.Config, valid); (err == nil) != tc.ok || err == nil && fp != server.Fingerprint {
			t.Fatal(tc, err)
		}
	}
}
func TestInstallationReceipt(t *testing.T) {
	n, server := registryNetwork(t)
	q := n.state.installationRequest()
	valid := installation(server, q)
	if err := n.verifyInstallation(&valid, q); err != nil {
		t.Fatal(err)
	}
	for i, change := range []func(*batchReceipt){
		func(v *batchReceipt) { v.Receipt.AcceptedAt = "" },
		func(v *batchReceipt) { v.Receipt.CheckpointDate = "" },
		func(v *batchReceipt) { v.ProtocolVersion = "" },
		func(v *batchReceipt) { v.RegistryScope = "" },
		func(v *batchReceipt) { v.BatchID = "" },
		func(v *batchReceipt) { v.DeploymentID = "" },
		func(v *batchReceipt) { v.IdempotencyKey = "" },
		func(v *batchReceipt) { v.Receipt.RegistryScope = "" },
		func(v *batchReceipt) { v.Receipt.LedgerIndex = 0 },
		func(v *batchReceipt) { v.Receipt.QualifiedMAUCount = 1 },
		func(v *batchReceipt) { v.Receipt.Kind = "" },
		func(v *batchReceipt) { v.Receipt.RulesetVersion = "" },
		func(v *batchReceipt) { v.Receipt.Period = "" },
		func(v *batchReceipt) { v.Receipt.BatchHash = "" },
		func(v *batchReceipt) { v.Receipt.PreviousEntryHash = "" },
		func(v *batchReceipt) { v.Receipt.RegistryKeyID = "" },
		func(v *batchReceipt) { v.Receipt.RegistryPublicKey = "" },
		func(v *batchReceipt) { v.Receipt.EntryHash = "" },
		func(v *batchReceipt) { v.Receipt.Signature = "" },
		func(v *batchReceipt) { v.Receipt.Signature = server.Sign(nil) },
	} {
		v := valid
		change(&v)
		if n.verifyInstallation(&v, q) != ErrState {
			t.Fatal(i)
		}
	}

}
func TestEnrollmentResume(t *testing.T) {
	ctx := t.Context()
	c := nodeConfig(t)
	node, err := InitializeNode(c)
	if err != nil {
		t.Fatal(err)
	}
	server := testSigner(t)
	c.ExpectedFingerprint = server.Fingerprint
	var regKey, installKey string
	attempts := 0
	client := offlineClient(t, c, func(w http.ResponseWriter, r *http.Request) {
		attempts++
		switch r.URL.Path {
		case p.RegistrationPath:
			var q p.RegistrationRequest
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.PublicKey != node.PublicKey || q.Signature == "" {
				t.Fatal("registration")
			}
			if attempts == 1 {
				regKey = q.IdempotencyKey
				w.WriteHeader(503)
				return
			}
			if attempts != 2 || regKey != q.IdempotencyKey {
				t.Fatal("registration retry")
			}
			response(registration(server, node))(w, r)
		case p.BatchPath:
			var q p.BatchRequest
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.DeploymentID != depID || q.Signature == "" {
				t.Fatal("installation")
			}
			if attempts == 3 {
				installKey = q.IdempotencyKey
				w.WriteHeader(503)
				return
			}
			if attempts != 4 || installKey != q.IdempotencyKey {
				t.Fatal("installation retry")
			}
			response(installation(server, q))(w, r)
		default:
			t.Fatal(r.URL.Path)
		}
	})
	if _, err = client.Enroll(ctx, node, false); err != ErrMissingState {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err = client.Enroll(ctx, node, true); err == nil {
			t.Fatal(i)
		}
	}
	for i := 0; i < 2; i++ {
		got, err := client.Enroll(ctx, node, false)
		if err != nil || !got.Duplicate || got.BatchID != batchID || got.LedgerIndex != 1 || attempts != 4 {
			t.Fatal(got, attempts, err)
		}
	}
	network, err := OpenNetwork(c, depID)
	if err != nil {
		t.Fatal(err)
	}
	network.Close()
	if network.DeploymentID() != depID || network.keyID() != keyID(server) || network.Scope() != scope {
		t.Fatal("identity")
	}
	if _, err = OpenNetwork(c, "other"); err != ErrState {
		t.Fatal(err)
	}
	c.Enabled = false
	if _, err = OpenNetwork(c, depID); err == nil {
		t.Fatal("disabled")
	}
	c.ExpectedFingerprint = hash
	if _, err = OpenNetwork(c, depID); err != ErrState {
		t.Fatal(err)
	}
	c.ExpectedFingerprint = ""
	if _, err = OpenNetwork(c, depID); err != ErrTrust {
		t.Fatal(err)
	}
}
func TestEnrollmentFailures(t *testing.T) {
	for _, name := range []string{"confirmation", "scope", "store", "registration", "save registration", "installation", "receipt", "save installation", "reconnect", "success"} {
		t.Run(name, func(t *testing.T) {
			c := nodeConfig(t)
			node, server := testSigner(t), testSigner(t)
			c.ExpectedFingerprint = server.Fingerprint
			switch name {
			case "confirmation":
				c.Confirmed = false
			case "scope":
				c.Scope = ""
			case "store":
				c.StateDir = ""
			}
			breakState := func() {
				path := filepath.Join(c.StateDir, "deployment-state.json")
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				makeDir(t, path)
			}
			client := offlineClient(t, c, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == p.RegistrationPath {
					reg := registration(server, node)
					if name == "registration" {
						reg.RegisteredAt = ""
					}
					if name == "save registration" {
						breakState()
					}
					response(reg)(w, r)
					return
				}
				var q p.BatchRequest
				if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
					t.Fatal(err)
				}
				b := installation(server, q)
				switch name {
				case "installation":
					b.Receipt.Signature = ""
				case "save installation":
					breakState()
				case "receipt":
					makeDir(t, filepath.Join(c.StateDir, "receipts", "installation-test-"+batchID+".json"))
				case "reconnect":
					putFile(t, filepath.Join(c.StateDir, "archives"), nil)
				}
				response(b)(w, r)
			})
			got, err := client.Enroll(t.Context(), node, true)
			if (err == nil) != (name == "success") || err == nil && got.Duplicate {
				t.Fatal(got, err)
			}
		})
	}
}
func TestOpenNetworkState(t *testing.T) {
	c := nodeConfig(t)
	server := testSigner(t)
	c.ExpectedFingerprint = server.Fingerprint
	if _, err := OpenNetwork(c, depID); err != ErrNode {
		t.Fatal(err)
	}
	node, err := InitializeNode(c)
	if err != nil {
		t.Fatal(err)
	}
	bad := c
	bad.StateDir = ""
	if _, err = OpenNetwork(bad, depID); err != ErrState {
		t.Fatal(err)
	}
	if _, err = OpenNetwork(c, depID); err != ErrMissingState {
		t.Fatal(err)
	}
	store, _ := openStore(c.StateDir)
	s, err := store.load(c, node, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = OpenNetwork(c, depID); err != ErrState {
		t.Fatal(err)
	}
	s.Registration = &registrationState{registration(server, node)}
	s.DeploymentID = depID
	s.TrustedFingerprint = server.Fingerprint
	s.Registration.Receipt.ReceiptSignature = ""
	if err = store.save(s, true); err != nil {
		t.Fatal(err)
	}
	if _, err = OpenNetwork(c, depID); err != ErrState {
		t.Fatal(err)
	}
}
