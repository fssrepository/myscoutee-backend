package registry

import (
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoredReceiptValidation(t *testing.T) {
	for _, s := range []string{"?", "{}"} {
		if new(registrationReceipt).UnmarshalJSON([]byte(s)) != ErrState || new(batchReceipt).UnmarshalJSON([]byte(s)) != ErrState {
			t.Fatal(s)
		}
	}
	var r registrationReceipt
	if r.UnmarshalJSON([]byte(`{"duplicate":true}`)) != nil || !r.Duplicate {
		t.Fatal(r)
	}
	var b batchReceipt
	if b.UnmarshalJSON([]byte(`{"duplicate":false}`)) != ErrState || b.UnmarshalJSON([]byte(`{"duplicate":false,"receipt":{"qualified_mau_count":0}}`)) != nil {
		t.Fatal(b)
	}
}
func TestLocalStateFields(t *testing.T) {
	s := localState{Schema: 1, Version: p.Version, Scope: scope, Fingerprint: hash, SoftwareVersion: "1", Period: "2026-03", RegistrationKey: "register", InstallationKey: "installation", UpdatedAt: stamp}
	if err := s.validate(); err != nil {
		t.Fatal(err)
	}
	for i, change := range []func(*localState){
		func(v *localState) { v.Schema = 0 }, func(v *localState) { v.Version = "" }, func(v *localState) { v.Scope = "" }, func(v *localState) { v.Fingerprint = "" }, func(v *localState) { v.RegistrationKey = "" }, func(v *localState) { v.InstallationKey = "" }, func(v *localState) { v.Period = "2026-13" },
		func(v *localState) { v.SoftwareVersion = "x\ny" }, func(v *localState) { v.SoftwareVersion = strings.Repeat("x", 129) }, func(v *localState) { v.UpdatedAt = "bad" }, func(v *localState) { v.TrustedFingerprint = "x" }, func(v *localState) { v.DeploymentID = "d" },
		func(v *localState) { v.DeploymentID = depID; v.Registration = &registrationState{} }, func(v *localState) { v.Registration = &registrationState{} }, func(v *localState) { v.Installation = &batchReceipt{} },
	} {
		v := s
		change(&v)
		if v.validate() != ErrState {
			t.Fatal(i)
		}
	}
	s.TrustedFingerprint = hash
	s.DeploymentID = depID
	s.Registration = &registrationState{}
	s.Registration.Receipt.DeploymentID = depID
	s.Registration.Receipt.RegistryScope = scope
	s.Installation = &batchReceipt{}
	if s.validate() != ErrState {
		t.Fatal("missing installation scope")
	}
	s.Installation.RegistryScope = scope
	if s.validate() != ErrState {
		t.Fatal("missing receipt scope")
	}
	s.Installation.Receipt.RegistryScope = scope
	if err := s.validate(); err != nil {
		t.Fatal(err)
	}
}

func TestRegistryStateFiles(t *testing.T) {
	c := nodeConfig(t)
	node := testSigner(t)
	for _, path := range []string{"", ".", "/", "bad\x00"} {
		if _, err := openStore(path); err != ErrState {
			t.Fatal(path, err)
		}
	}
	if restrictDirectory(directory(c.StateDir)) != ErrState {
		t.Fatal("absent directory")
	}
	store, err := openStore(c.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	fd, err := directory(store.dir)
	if err != nil {
		t.Fatal(err)
	}
	fd.Close()
	if restrictDirectory(fd, nil) != ErrState {
		t.Fatal("closed directory")
	}
	if _, err = readStored(store.dir, nil); err != ErrState || writeStored(store.dir, 1, true) != ErrState {
		t.Fatal("invalid destination")
	}
	path := filepath.Join(store.dir, "deployment-state.json")
	for _, value := range []any{make(chan int), strings.Repeat("x", stateLimit)} {
		if writeStored(path, value, true) != ErrState {
			t.Fatal("invalid value")
		}
	}
	if _, err = store.load(c, node, false); err != ErrMissingState {
		t.Fatal(err)
	}
	bad := c
	bad.Scope = "?"
	if _, err = store.load(bad, node, true); err != ErrState {
		t.Fatal(err)
	}
	first, err := store.load(c, node, true)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.load(c, node, false)
	if err != nil || *first != *second {
		t.Fatal(err)
	}
	if err = store.save(first, false); err != ErrState {
		t.Fatal("overwrite")
	}
	if _, err = store.load(bad, node, false); err != ErrState {
		t.Fatal(err)
	}
	if _, err = store.load(c, testSigner(t), false); err != ErrNode {
		t.Fatal(err)
	}
	for _, v := range []string{"", "?", "{}"} {
		putFile(t, path, []byte(v))
		if _, err = store.load(c, node, false); err != ErrState {
			t.Fatal(v, err)
		}
	}
	b := batchReceipt{}
	if store.installation(&b, false) != ErrState {
		t.Fatal("invalid batch")
	}
	b.BatchID = batchID
	if err := store.installation(&b, true); err != nil {
		t.Fatal(err)
	}
	if err := store.installation(&b, false); err != nil {
		t.Fatal(err)
	}
	for replay := 1; replay <= 2; replay++ {
		if err := store.installation(&b, true); err != nil {
			t.Fatalf("installation replay %d: %v", replay, err)
		}
	}
	b.Duplicate = true
	if store.installation(&b, true) != ErrState {
		t.Fatal("conflict")
	}
	putFile(t, filepath.Join(store.dir, "receipts", "installation-test-"+batchID+".json"), nil)
	if store.installation(&b, true) != ErrState {
		t.Fatal("corrupt")
	}
}
