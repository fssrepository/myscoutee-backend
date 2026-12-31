package registry

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"github.com/fssrepository/myscoutee-backend/go/domain/registry/config"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

func nodeConfig(t *testing.T) config.Registry {
	t.Helper()
	root := t.TempDir()
	c := clientConfig()
	c.PrivateKey = filepath.Join(root, "keys", "private.pem")
	c.PublicKey = filepath.Join(root, "keys", "public.der")
	c.StateDir = filepath.Join(root, "state")
	return c
}
func putFile(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}
func makeDir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
}
func TestRegistryFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "key")
	if _, err := readRegular(path, 1); err == nil {
		t.Fatal("missing")
	}
	if syncDirectory(path) == nil || writeAtomic(filepath.Join(path, "file"), nil, 0600, false) == nil {
		t.Fatal("nonexistent parent")
	}
	putFile(t, path, nil)
	if _, err := readRegular(path, 1); err == nil {
		t.Fatal("empty")
	}
	if _, err := readRegular(dir, 1); err == nil {
		t.Fatal("directory")
	}
	if writeAtomic(path, []byte("ab"), 0600, false) == nil || writeAtomic(path, []byte("ab"), 0600, true) != nil {
		t.Fatal("overwrite")
	}
	if _, err := readRegular(path, 1); err == nil {
		t.Fatal("too large")
	}
	if prepareParent(filepath.Join(path, "child")) == nil || prepareParent("invalid\x00name") == nil {
		t.Fatal("parent")
	}
	if _, err := regular("bad\x00path"); err == nil {
		t.Fatal("path")
	}
	missing := filepath.Join(dir, "empty")
	if err := ensureParents(missing, func(string, os.FileMode) error { return os.ErrPermission }); err == nil {
		t.Fatal("mkdir")
	}
	if err := ensureParents(missing, func(path string, m os.FileMode) error { makeDir(t, path); return os.ErrExist }); err != nil {
		t.Fatal(err)
	}
	if state, err := preserved(missing); err != nil || state {
		t.Fatal(state, err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	if _, err = readLimited(file, 2); err == nil {
		t.Fatal("stat")
	}
	info, _ := os.Stat(path)
	for _, r := range []io.Reader{strings.NewReader(""), strings.NewReader("abc"), iotest.ErrReader(io.ErrUnexpectedEOF)} {
		if _, err := readLimited(registryReader{r, info}, 2); err == nil {
			t.Fatal(r)
		}
	}
	for _, op := range []string{"chmod", "write", "sync", "close"} {
		f := &registryFile{fail: op}
		if err = persistFile(f, []byte("x"), 0600); !errors.Is(err, os.ErrPermission) || !f.closed {
			t.Fatal(op, err, f)
		}
	}
}

type registryReader struct {
	io.Reader
	info os.FileInfo
}

func (r registryReader) Stat() (os.FileInfo, error) { return r.info, nil }

type registryFile struct {
	fail   string
	closed bool
}

func (f *registryFile) op(name string) error {
	if name == f.fail {
		return os.ErrPermission
	}
	return nil
}
func (f *registryFile) Chmod(os.FileMode) error     { return f.op("chmod") }
func (f *registryFile) Write(p []byte) (int, error) { return len(p), f.op("write") }
func (f *registryFile) Sync() error                 { return f.op("sync") }
func (f *registryFile) Close() error                { f.closed = true; return f.op("close") }

func TestNodeLifecycle(t *testing.T) {
	c := nodeConfig(t)
	if s, fp := InspectNode(c); s != "MISSING" || fp != "" {
		t.Fatal(s, fp)
	}
	putFile(t, c.PublicKey, []byte("interrupted"))
	if s, _ := ObserveNode(c); s != "INCOMPLETE" {
		t.Fatal(s)
	}
	node, err := InitializeNode(c)
	if err != nil {
		t.Fatal(err)
	}
	if s, fp := InspectNode(c); s != "READY" || fp != node.Fingerprint {
		t.Fatal(s, fp)
	}
	if err := os.Chmod(c.PrivateKey, 0644); err != nil {
		t.Fatal(err)
	}
	other, err := InitializeNode(c)
	if err != nil || !bytes.Equal(other.key, node.key) {
		t.Fatal(err)
	}
	if info, _ := os.Stat(c.PrivateKey); info.Mode().Perm() != 0600 {
		t.Fatal("private key mode")
	}
	if err = os.Remove(c.PublicKey); err != nil {
		t.Fatal(err)
	}
	if _, err = InitializeNode(c); err == nil {
		t.Fatal("replaced existing private key")
	}
	if _, err = LoadSigner(c); err == nil {
		t.Fatal("missing public")
	}
	pub, _ := base64.StdEncoding.DecodeString(node.PublicKey)
	for _, v := range [][]byte{{1}, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}), []byte(testSigner(t).PublicKey)} {
		putFile(t, c.PublicKey, v)
		if _, err = LoadSigner(c); err == nil {
			t.Fatal("invalid public")
		}
	}
	otherPub, _ := base64.StdEncoding.DecodeString(testSigner(t).PublicKey)
	putFile(t, c.PublicKey, otherPub)
	if s, _ := ObserveNode(c); s != "INCOMPLETE" {
		t.Fatal(s)
	}
}
func TestInvalidDeploymentKey(t *testing.T) {
	c := nodeConfig(t)
	if _, err := LoadSigner(c); err == nil {
		t.Fatal("missing")
	}
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := x509.MarshalPKCS8PrivateKey(ec)
	encoded := func(b []byte, headers map[string]string) []byte {
		return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Headers: headers, Bytes: b})
	}
	for _, data := range [][]byte{[]byte("invalid"), []byte("-----BEGIN PRIVATE KEY-----"), append([]byte("-----BEGIN PRIVATE KEY-----\n"), pem.EncodeToMemory(&pem.Block{Type: "OTHER", Bytes: raw})...), encoded(raw, map[string]string{"Type": "extra"}), append(encoded(raw, nil), 1), encoded([]byte{1}, nil), encoded(raw, nil)} {
		putFile(t, c.PrivateKey, data)
		if _, err := LoadSigner(c); err == nil {
			t.Fatal("invalid private key")
		}
	}
}

func TestNodeRefusesUnsafePaths(t *testing.T) {
	for _, name := range []string{"same", "parent", "permissions", "private", "public", "state", "preserved"} {
		t.Run(name, func(t *testing.T) {
			c := nodeConfig(t)
			switch name {
			case "same":
				c.PublicKey = c.PrivateKey
			case "parent":
				putFile(t, filepath.Dir(c.PrivateKey), nil)
			case "permissions":
				makeDir(t, filepath.Dir(c.PrivateKey))
				if err := os.Chmod(filepath.Dir(c.PrivateKey), 0755); err != nil {
					t.Fatal(err)
				}
			case "private":
				makeDir(t, c.PrivateKey)
			case "public":
				makeDir(t, c.PublicKey)
			case "state":
				putFile(t, c.StateDir, []byte("state"))
			case "preserved":
				putFile(t, filepath.Join(c.StateDir, "state"), []byte("state"))
			}
			if _, err := InitializeNode(c); err == nil {
				t.Fatal("unsafe node initialized")
			}
			if name == "private" || name == "public" {
				if state, _ := ObserveNode(c); state != "INCOMPLETE" {
					t.Fatal(state)
				}
			}
		})
	}
}
func TestNodeSetupFailures(t *testing.T) {
	for _, name := range []string{"private path", "public path", "stat", "directory", "open", "lock", "key", "mode", "remove", "sync", "generate", "encode public", "encode private", "write public", "write private", "concurrent", "irregular"} {
		t.Run(name, func(t *testing.T) {
			c := nodeConfig(t)
			ops := nodeOperations()
			denied := os.ErrPermission
			switch name {
			case "private path", "public path":
				ops.abs = func(path string) (string, error) {
					if name == "private path" || path == c.PublicKey {
						return "", denied
					}
					return path, nil
				}
			case "stat":
				ops.stat = func(string) (os.FileInfo, error) { return nil, denied }
			case "directory":
				putFile(t, c.StateDir, nil)
				ops.stat = func(string) (os.FileInfo, error) { return os.Stat(c.StateDir) }
			case "open":
				ops.openDir = func(string) (*os.File, error) { return nil, denied }
			case "lock":
				ops.lock = func(int, int) error { return denied }
			case "key", "mode":
				if _, err := InitializeNode(c); err != nil {
					t.Fatal(err)
				}
				ops.openFile = func(path string, flags int, mode os.FileMode) (*os.File, error) {
					if name == "key" {
						return nil, denied
					}
					fd, err := os.Open(path)
					if err == nil {
						fd.Close()
					}
					return fd, err
				}
			case "remove", "sync":
				putFile(t, c.PublicKey, []byte("interrupted"))
				if name == "remove" {
					ops.remove = func(string) error { return denied }
				} else {
					ops.syncDir = func(string) error { return denied }
				}
			case "generate":
				ops.generate = func(io.Reader) (ed25519.PublicKey, ed25519.PrivateKey, error) { return nil, nil, denied }
			case "encode public":
				ops.encodePublic = func(any) ([]byte, error) { return nil, denied }
			case "encode private":
				ops.encodePrivate = func(any) ([]byte, error) { return nil, denied }
			default:
				ops.write = func(path string, data []byte, mode os.FileMode, replace bool) error {
					if name == "write public" {
						return denied
					}
					if path == c.PublicKey {
						return writeAtomic(path, data, mode, replace)
					}
					switch name {
					case "concurrent":
						putFile(t, path, []byte("other"))
					case "irregular":
						makeDir(t, path)
					}
					return denied
				}
			}
			if _, err := ops.initialize(c); err == nil {
				t.Fatal("setup succeeded")
			}
			if name == "write private" || name == "concurrent" || name == "irregular" {
				found, err := regular(c.PublicKey)
				if err != nil || found != (name != "write private") {
					t.Fatal("rollback", found, err)
				}
			}
		})
	}
}

func TestNodePublicationFailure(t *testing.T) {
	c := nodeConfig(t)
	if _, err := InitializeNode(c); err != nil {
		t.Fatal(err)
	}
	ops := nodeOperations()
	ops.encodePublic = func(any) ([]byte, error) { return nil, os.ErrInvalid }
	if _, err := ops.loadSigner(c); err == nil {
		t.Fatal("encoding error ignored")
	}
	f, err := os.CreateTemp(filepath.Dir(c.PrivateKey), "pending")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if publishFile(f, c.PrivateKey, nil, 0600, true) == nil {
		t.Fatal("published incomplete file")
	}
	if _, err = LoadSigner(c); err != nil {
		t.Fatal(err)
	}
}
