package registry

import (
	"errors"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func archiveInput(t *testing.T) (*Network, *Signer, journalEntry) {
	t.Helper()
	n, s := registryNetwork(t)
	e := actionEntry(n, s, p.OperatorActionRequest{Action: p.OperatorActionDeactivateDeployment}, 1)
	if n.saveEntry(e) != nil || n.store.save(n.state, false) != nil {
		t.Fatal("archive input")
	}
	return n, s, e
}
func archived(t *testing.T) (*Network, *Signer, *BindingArchive) {
	t.Helper()
	n, s, e := archiveInput(t)
	a, err := n.Archive(e.Receipt, stamp, "operator")
	if err != nil {
		t.Fatal(err)
	}
	return n, s, a
}
func TestArchiveValidation(t *testing.T) {
	n, _, e := archiveInput(t)
	valid := e.Receipt
	for i, change := range []func(*p.OperatorActionReceipt){
		func(v *p.OperatorActionReceipt) { v.Action = "" },
		func(v *p.OperatorActionReceipt) { v.DeploymentID = "" },
		func(v *p.OperatorActionReceipt) { v.SubjectDeploymentID = "" },
		func(v *p.OperatorActionReceipt) { v.RegistryScope = "" },
		func(v *p.OperatorActionReceipt) { v.RegistryKeyID = "" },
		func(v *p.OperatorActionReceipt) { v.ActionID = "" },
		func(v *p.OperatorActionReceipt) { v.ActionID = actionID },
		func(v *p.OperatorActionReceipt) { v.Signature = "" },
	} {
		v := valid
		change(&v)
		if _, err := n.Archive(v, stamp, "operator"); err != ErrState {
			t.Fatal(i, err)
		}
	}

	for _, args := range [][2]string{{stamp, ""}, {stamp, strings.Repeat("x", 513)}, {"bad", "actor"}} {
		if _, err := n.Archive(valid, args[0], args[1]); err != ErrState {
			t.Fatal(args)
		}
	}
	n.Config.BaseURL = strings.Repeat("x", 2049)
	if _, err := n.Archive(valid, stamp, "operator"); err != ErrState {
		t.Fatal("base url")
	}
	n.Config.BaseURL = endpoint
	path := actionFile(n, e)
	putFile(t, path, nil)
	if _, err := n.Archive(valid, stamp, "operator"); err != ErrState {
		t.Fatal("corrupt")
	}
	e.Signature = ""
	if writeStored(path, e, true) != nil {
		t.Fatal("entry")
	}
	if _, err := n.Archive(valid, stamp, "operator"); err != ErrState {
		t.Fatal("signature")
	}
}
func TestArchivePublication(t *testing.T) {
	for _, name := range []string{"root", "file", "receipts", "conflict", "archived receipts", "changed state", "retry"} {
		t.Run(name, func(t *testing.T) {
			n, _, e := archiveInput(t)
			dir := n.store.dir
			root := filepath.Join(dir, "archives")
			switch name {
			case "root":
				putFile(t, root, []byte("x"))
			case "file":
				putFile(t, filepath.Join(dir, "deployment-state.json"), nil)
			case "receipts":
				makeDir(t, filepath.Join(dir, "receipts", "folder"))
			default:
				a, err := n.Archive(e.Receipt, stamp, "operator")
				if err != nil || a.Restore() != nil || a.Restore() != nil {
					t.Fatal(err)
				}
				if name == "conflict" {
					n.Config.BaseURL = "https://other.test"
				}
				if name == "changed state" {
					putFile(t, filepath.Join(dir, "deployment-state.json"), []byte("{}"))
				}
				if name == "archived receipts" {
					makeDir(t, filepath.Join(a.archive, "receipts", "folder"))
				}
			}
			if _, err := n.Archive(e.Receipt, stamp, "retry"); (err == nil) != (name == "retry") {
				t.Fatal(err)
			}
		})
	}
}
func TestArchiveRollback(t *testing.T) {
	n, _, a := archived(t)
	if a.Restore() != nil {
		t.Fatal("restore")
	}
	files, err := bindingFiles(a.active)
	if err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
	removed := 0
	err = a.retire(files, func(path string) error {
		removed++
		if removed == 2 {
			return os.ErrPermission
		}
		return os.Remove(path)
	})
	if !errors.Is(err, ErrState) || removed != 2 {
		t.Fatal(err, removed)
	}
	if entries, err := n.journal(); err != nil || len(entries) != 1 {
		t.Fatal("receipt lost", err)
	}
	active, archive := filepath.Join(a.active, files[0]), filepath.Join(a.archive, files[0])
	putFile(t, active, []byte("different"))
	if a.retire(files, os.Remove) != ErrState || a.Restore() != ErrState {
		t.Fatal("conflict")
	}
	putFile(t, active, nil)
	if a.retire(files, os.Remove) != ErrState || a.Restore() != ErrState {
		t.Fatal("empty active")
	}
	if err = os.Remove(active); err != nil {
		t.Fatal(err)
	}
	makeDir(t, active)
	if a.Restore() != ErrState {
		t.Fatal("nonregular")
	}
	if err = os.RemoveAll(filepath.Dir(active)); err != nil {
		t.Fatal(err)
	}
	if a.Restore() != ErrState || syncBinding(a.active) == nil {
		t.Fatal("missing parent")
	}
	makeDir(t, filepath.Dir(active))
	if a.Restore() != nil {
		t.Fatal("restore")
	}
	putFile(t, archive, nil)
	if a.retire(files, os.Remove) != ErrState || a.Restore() != ErrState {
		t.Fatal("empty archive")
	}
	makeDir(t, filepath.Join(a.archive, "receipts", "folder"))
	if a.Restore() != ErrState {
		t.Fatal("invalid file")
	}
}
func TestPublishErrors(t *testing.T) {
	dir := t.TempDir()
	a := BindingArchive{active: dir, archive: filepath.Join(dir, "binding-"+actionID)}
	m := archiveManifest{Schema: 1, ID: actionID}
	if a.Restore() != ErrState {
		t.Fatal("missing manifest")
	}
	putFile(t, filepath.Join(dir, "nested", "file"), []byte("file"))
	if a.publish(m, []string{"nested/file"}) != ErrState {
		t.Fatal("destination missing")
	}
	for _, name := range []string{"mkdir", "manifest", "sync", "rename", "root"} {
		ops := archivePublication{os.Mkdir, os.Rename, syncBinding, syncDirectory}
		fail := func(string) error { return os.ErrPermission }
		v := m
		switch name {
		case "mkdir":
			ops.mkdir = func(string, os.FileMode) error { return os.ErrPermission }
		case "manifest":
			v.BaseURL = strings.Repeat("x", stateLimit)
		case "sync":
			ops.syncBinding = fail
		case "rename":
			ops.rename = func(string, string) error { return os.ErrPermission }
		case "root":
			ops.syncDirectory = fail
		}
		if a.publishWith(v, nil, ops) != ErrState {
			t.Fatal(name)
		}
	}
	for _, path := range []string{"bad\x00", filepath.Join(dir, "absent", "nested"), filepath.Join(dir, "nested", "file")} {
		a.archive = path
		if a.publish(m, nil) != ErrState {
			t.Fatal(path)
		}
	}
}
func TestArchiveManifest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "archive-manifest.json")
	if _, err := manifest(dir); err != ErrState {
		t.Fatal(err)
	}
	putFile(t, path, nil)
	if _, err := manifest(dir); err != ErrState {
		t.Fatal(err)
	}
	for _, v := range []archiveManifest{{}, {Schema: 1}, {Schema: 1, ID: actionID}} {
		if writeStored(path, v, true) != nil {
			t.Fatal("write")
		}
		if _, err := manifest(dir); err != ErrState {
			t.Fatal(v)
		}
	}
	if _, err := bindingFiles(dir); err != ErrState {
		t.Fatal("missing receipts")
	}
}
func TestArchiveReconnect(t *testing.T) {
	for _, name := range []string{"manifest", "journal", "other", "scope", "fingerprint", "reactivate", "deactivated", "active"} {
		t.Run(name, func(t *testing.T) {
			n, server, a := archived(t)
			ctx := t.Context()
			putFile(t, filepath.Join(filepath.Dir(a.archive), "extra"), nil)
			switch name {
			case "manifest":
				putFile(t, filepath.Join(a.archive, "archive-manifest.json"), nil)
			case "journal":
				putFile(t, filepath.Join(a.active, "receipts", "operator-action-bad.json"), nil)
			case "other":
				n.state.DeploymentID = otherDep
			case "scope":
				n.state.Scope = "other"
			case "fingerprint":
				n.state.TrustedFingerprint = hash
			case "deactivated":
				if a.Restore() != nil {
					t.Fatal("restore")
				}
			case "active":
				if n.saveEntry(actionEntry(n, server, p.OperatorActionRequest{Action: p.OperatorActionReactivateDeployment}, 2)) != nil {
					t.Fatal("save")
				}
			case "reactivate":
				if n.saveEntry(actionEntry(n, server, claimRequest(), 2)) != nil {
					t.Fatal("claim")
				}
				n.http.Transport = actionHandler(t, n, server, 3)
			}
			if err := n.reconnect(ctx); (err != nil) != (name == "manifest" || name == "journal") {
				t.Fatal(err)
			}
			if name == "reactivate" {
				if entries, err := n.journal(); err != nil || len(entries) != 2 || entries[1].Action != p.OperatorActionReactivateDeployment {
					t.Fatal(err)
				}
			}
		})
	}
}
