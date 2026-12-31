package registry

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"github.com/cloudflare/circl/oprf"
	"github.com/fssrepository/myscoutee-backend/go/internal/testhttp"
	"github.com/fssrepository/myscoutee-base/server/go/common/security/crypto"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"net/http"
	"strings"
	"testing"
)

func TestNormalizeEmail(t *testing.T) {
	for _, bad := range []string{"@example.test", "x@", "x\r@example.test", strings.Repeat("😀", 160) + "@a"} {
		if _, err := NormalizeEmail(bad); err != ErrInput {
			t.Fatal(bad)
		}
	}
	if s, err := NormalizeEmail("  E\u0301VA@Example.test "); err != nil || s != "éva@example.test" {
		t.Fatal(s, err)
	}
}
func identityServer(t *testing.T, s *Signer) (oprf.VerifiableServer, p.GlobalIdentityVOPRFKey) {
	t.Helper()
	sk, err := oprf.GenerateKey(oprf.SuiteP256, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := sk.Public().MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	k := p.GlobalIdentityVOPRFKey{ProtocolVersion: p.Version, RegistryScope: scope, KeyVersion: 1, Suite: p.GlobalIdentityVOPRFSuite, Mode: p.GlobalIdentityVOPRFMode, PublicKey: base64.StdEncoding.EncodeToString(pub), Status: p.GlobalIdentityKeyActive, ActivatedAt: stamp, RegistryKeyID: keyID(s), RegistryPublicKey: s.PublicKey}
	k.Signature = s.Sign(p.GlobalIdentityVOPRFKeyMessage(k))
	return oprf.NewVerifiableServer(oprf.SuiteP256, sk), k
}
func TestIdentityPublicKey(t *testing.T) {
	n, s := registryNetwork(t)
	if _, err := n.CurrentIdentityKey(t.Context()); err == nil {
		t.Fatal("offline")
	}
	_, valid := identityServer(t, s)
	for i, change := range []func(*p.GlobalIdentityVOPRFKey){
		func(v *p.GlobalIdentityVOPRFKey) { v.ProtocolVersion = "" },
		func(v *p.GlobalIdentityVOPRFKey) { v.RegistryScope = "" },
		func(v *p.GlobalIdentityVOPRFKey) { v.KeyVersion = 0 },
		func(v *p.GlobalIdentityVOPRFKey) { v.Suite = "" },
		func(v *p.GlobalIdentityVOPRFKey) { v.Mode = "" },
		func(v *p.GlobalIdentityVOPRFKey) { v.Status = "" },
		func(v *p.GlobalIdentityVOPRFKey) { v.RegistryKeyID = "" },
		func(v *p.GlobalIdentityVOPRFKey) { v.RegistryPublicKey = "" },
		func(v *p.GlobalIdentityVOPRFKey) { v.ActivatedAt = "" },
		func(v *p.GlobalIdentityVOPRFKey) { v.Signature = "" },
	} {
		v := valid
		change(&v)
		n.http.Transport = response(v)
		if _, err := n.CurrentIdentityKey(t.Context()); err != ErrProtocol {
			t.Fatal(i, err)
		}
	}

	for _, bad := range []string{"?", "AA==", base64.StdEncoding.EncodeToString(make([]byte, 33))} {
		v := valid
		v.PublicKey = bad
		v.Signature = s.Sign(p.GlobalIdentityVOPRFKeyMessage(v))
		n.http.Transport = response(v)
		if _, err := n.CurrentIdentityKey(t.Context()); err != ErrProtocol {
			t.Fatal(bad, err)
		}
	}
}

func TestIdentityEvaluation(t *testing.T) {
	n, s := registryNetwork(t)
	server, k := identityServer(t, s)
	n.http.Transport = response(k)
	ctx := t.Context()
	key, err := n.CurrentIdentityKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const email = "person@example.test"
	if _, err := n.EvaluateIdentity(ctx, key, ""); err == nil {
		t.Fatal("empty")
	}
	n.http.Transport = response(nil)
	if _, err := n.EvaluateIdentity(ctx, key, email); err == nil {
		t.Fatal("offline")
	}
	n.http.Transport = response(struct{}{})
	if _, err := n.EvaluateIdentity(ctx, key, email); err != ErrProtocol {
		t.Fatal(err)
	}
	var mutate func(*p.GlobalIdentityEvaluationResponse)
	var resign bool
	n.http.Transport = testhttp.Handler(func(w http.ResponseWriter, r *http.Request) {
		var q p.GlobalIdentityEvaluationRequest
		if r.URL.Path != p.GlobalIdentityEvaluatePath || json.NewDecoder(r.Body).Decode(&q) != nil || q.PayloadHash != p.Digest(p.GlobalIdentityEvaluationPayload(q.KeyVersion, q.Suite, q.BlindedElement)) {
			t.Fatal("unexpected evaluation request")
		}
		raw, err := base64.StdEncoding.DecodeString(q.BlindedElement)
		if err != nil {
			t.Fatal(err)
		}
		element := oprf.SuiteP256.Group().NewElement()
		if err := element.UnmarshalBinary(raw); err != nil {
			t.Fatal(err)
		}
		result, err := server.Evaluate(&oprf.EvaluationRequest{Elements: []oprf.Blinded{element}})
		if err != nil {
			t.Fatal(err)
		}
		value, err := result.Elements[0].MarshalBinaryCompress()
		if err != nil {
			t.Fatal(err)
		}
		proof, err := result.Proof.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		v := p.GlobalIdentityEvaluationResponse{ProtocolVersion: p.Version, RegistryScope: scope, DeploymentID: depID, KeyVersion: k.KeyVersion, Suite: k.Suite, PublicKey: k.PublicKey, EvaluatedAt: stamp, RegistryKeyID: n.keyID(), RegistryPublicKey: s.PublicKey, EvaluatedElement: base64.StdEncoding.EncodeToString(value), Proof: base64.StdEncoding.EncodeToString(proof)}
		v.RequestHash = p.Digest(p.CanonicalRequest("POST", r.URL.Path, p.Version, scope, depID, q.Timestamp, q.Nonce, q.IdempotencyKey, q.PayloadHash))
		if resign {
			mutate(&v)
		}
		v.ResponseHash = p.Digest(p.GlobalIdentityEvaluationResult(v.KeyVersion, v.Suite, v.PublicKey, v.EvaluatedElement, v.Proof))
		v.ReceiptSignature = s.Sign(p.GlobalIdentityEvaluationReceiptMessage(p.Version, scope, depID, v.KeyVersion, v.Suite, v.RequestHash, v.ResponseHash, stamp, n.keyID()))
		if !resign && mutate != nil {
			mutate(&v)
		}
		response(v)(w, r)
	})
	input, _ := crypto.Canonical(false, "myscoutee-global-identity-email-v1", email)
	output, err := server.FullEvaluate(input)
	if err != nil {
		t.Fatal(err)
	}
	want := p.Digest(p.NetworkIdentityCommitmentMessage(k.KeyVersion, k.Suite, base64.StdEncoding.EncodeToString(output)))
	for range 2 {
		if got, err := n.EvaluateIdentity(ctx, key, email); err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	for i, change := range []func(*p.GlobalIdentityEvaluationResponse){
		func(v *p.GlobalIdentityEvaluationResponse) { v.ProtocolVersion = "" },
		func(v *p.GlobalIdentityEvaluationResponse) { v.RegistryScope = "" },
		func(v *p.GlobalIdentityEvaluationResponse) { v.DeploymentID = "" },
		func(v *p.GlobalIdentityEvaluationResponse) { v.KeyVersion++ },
		func(v *p.GlobalIdentityEvaluationResponse) { v.Suite = "" },
		func(v *p.GlobalIdentityEvaluationResponse) { v.PublicKey = "" },
		func(v *p.GlobalIdentityEvaluationResponse) { v.RequestHash = "" },
		func(v *p.GlobalIdentityEvaluationResponse) { v.RegistryKeyID = "" },
		func(v *p.GlobalIdentityEvaluationResponse) { v.RegistryPublicKey = "" },
		func(v *p.GlobalIdentityEvaluationResponse) { v.EvaluatedAt = "" },
		func(v *p.GlobalIdentityEvaluationResponse) { v.ResponseHash = "" },
		func(v *p.GlobalIdentityEvaluationResponse) { v.ReceiptSignature = "" },
	} {
		mutate = change
		if _, err := n.EvaluateIdentity(ctx, key, email); err != ErrProtocol {
			t.Fatal(i, err)
		}
	}
	resign = true
	for i, change := range []func(*p.GlobalIdentityEvaluationResponse){
		func(v *p.GlobalIdentityEvaluationResponse) { v.EvaluatedElement = "?" },
		func(v *p.GlobalIdentityEvaluationResponse) { v.EvaluatedElement = "AA==" },
		func(v *p.GlobalIdentityEvaluationResponse) {
			v.EvaluatedElement = base64.StdEncoding.EncodeToString(make([]byte, 33))
		},
		func(v *p.GlobalIdentityEvaluationResponse) { v.Proof = "?" },
		func(v *p.GlobalIdentityEvaluationResponse) { v.Proof = "AA==" },
		func(v *p.GlobalIdentityEvaluationResponse) {
			v.Proof = base64.StdEncoding.EncodeToString(make([]byte, 64))
		},
	} {
		mutate = change
		if _, err := n.EvaluateIdentity(ctx, key, email); err != ErrProtocol {
			t.Fatal(i, err)
		}
	}
}

type failedEncoding struct{ oprf.Blinded }

func (failedEncoding) MarshalBinaryCompress() ([]byte, error) { return nil, ErrState }

type failedClient struct {
	blindError error
	output     [][]byte
}

func (c failedClient) Blind([][]byte) (*oprf.FinalizeData, *oprf.EvaluationRequest, error) {
	return nil, &oprf.EvaluationRequest{Elements: []oprf.Blinded{failedEncoding{}}}, c.blindError
}
func (c failedClient) Finalize(*oprf.FinalizeData, *oprf.Evaluation) ([][]byte, error) {
	return c.output, nil
}
func TestIdentityClientFailures(t *testing.T) {
	n, _ := registryNetwork(t)
	for _, err := range []error{ErrState, nil} {
		key := &IdentityKey{client: failedClient{blindError: err}}
		if _, got := n.EvaluateIdentity(t.Context(), key, "a@example.test"); got != ErrProtocol {
			t.Fatal(got)
		}
	}
	g := oprf.SuiteP256.Group()
	key := &IdentityKey{client: failedClient{}}
	if _, err := key.commitment(nil, g.Identity(), nil); err != ErrProtocol {
		t.Fatal(err)
	}
	if _, err := key.commitment(nil, g.Generator(), nil); err != ErrProtocol {
		t.Fatal(err)
	}
	for _, output := range [][][]byte{nil, {{1}}} {
		key.client = failedClient{output: output}
		if _, err := key.commitment(nil, g.Generator(), make([]byte, 64)); err != ErrProtocol {
			t.Fatal(err)
		}
	}
}
