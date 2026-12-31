package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/registry"
	"github.com/fssrepository/myscoutee-backend/go/domain/registry/config"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/common/security/crypto"
	"github.com/fssrepository/myscoutee-base/server/go/common/util"
	localization "github.com/fssrepository/myscoutee-base/server/go/domain/localization/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const operatorBase = "https://example.test"

type enrollmentStub struct {
	inspectErr, enrollErr, initErr, clientErr error
	state                                     string
	duplicate                                 bool
	closed                                    int
}

func (e *enrollmentStub) Close() { e.closed++ }
func (e *enrollmentStub) Inspect(context.Context) (*registry.Inspection, error) {
	return &registry.Inspection{Scope: "example", Version: "v1", Fingerprint: "fp", KeyID: "key"}, e.inspectErr
}
func (e *enrollmentStub) Enroll(_ context.Context, node *registry.Signer, create bool) (*registry.Enrollment, error) {
	return &registry.Enrollment{DeploymentID: "deploy", BatchID: "batch", Duplicate: e.duplicate}, e.enrollErr
}
func operatorLabels(t *testing.T) *localization.Cache {
	return localization.Consumer(func(context.Context, string, string, string) (localization.Bundle, error) {
		return localization.Bundle{Lang: "en", Version: "1", Data: map[string]string{"operator.registry.error.registry.unavailable": "Unavailable"}}, nil
	}).Messages(t.Context(), "en")
}
func registrationDB(t *testing.T, e *enrollmentStub, steps ...bson.D) (OperatorRegistry, *testdb.Mock) {
	t.Helper()
	s, db := operatorDB(t, nil, steps...)
	s.Labels = operatorLabels(t)
	s.enrollment = &registrationOps{
		client: func(config.Registry) (enrollmentClient, error) { return e, e.clientErr },
		observe: func(config.Registry) (string, *registry.Signer) {
			return e.state, &registry.Signer{Fingerprint: "node"}
		},
		inspect: func(config.Registry) (string, string) { return e.state, "node" },
		initialize: func(config.Registry) (*registry.Signer, error) {
			return &registry.Signer{Fingerprint: "node"}, e.initErr
		},
	}
	return s, db
}

func TestRegistrySettingsStorage(t *testing.T) {
	ctx := t.Context()
	ok, fail := testdb.Written(1), testdb.Failure()
	for i := range 6 {
		steps := []bson.D{ok, ok, ok, ok, ok}
		if i < 5 {
			steps[i] = fail
		}
		db := testdb.Offline(t, steps...)
		if err := EnsureRegistryIndexes(ctx, db.DB); (err != nil) != (i < 5) || len(db.Commands) != min(i+1, 5) {
			t.Fatal(i, err, len(db.Commands))
		}
	}
	s, _ := operatorDB(t, nil, ok, ok, testdb.Written(0), testdb.DuplicateKey(), fail)
	r := bson.M{}
	if s.save(ctx, r, time.Now()) != 200 || r["version"] != int64(0) || nested(r, "audit")["updatedBy"] != "operator" {
		t.Fatal(r)
	}
	r["version"] = int32(1)
	if s.save(ctx, r, time.Now()) != 200 || r["version"] != int64(2) || s.save(ctx, r, time.Now()) != 409 {
		t.Fatal(r)
	}
	if s.save(ctx, bson.M{"version": "invalid"}, time.Now()) != 409 || s.save(ctx, bson.M{}, time.Now()) != 409 || s.save(ctx, r, time.Now()) != 503 {
		t.Fatal("write errors")
	}
}

func TestRegistryTargets(t *testing.T) {
	demo := config.Registry{Demo: true, BaseURL: operatorBase, Scope: "example"}
	for _, tc := range []struct {
		cfg         config.Registry
		base, scope string
		want        int
	}{
		{config.Registry{}, "bad", "", 400}, {config.Registry{}, "http://example.test", "", 400}, {config.Registry{}, operatorBase, "?", 400},
		{config.Registry{}, operatorBase, "", 200}, {config.Registry{Demo: true}, "http://example.test", "example", 200},
		{config.Registry{Demo: true, BaseURL: "bad"}, "", "", 400}, {config.Registry{Demo: true, Scope: "!"}, operatorBase, "", 503},
		{demo, "bad", "", 400}, {demo, "https://other.test", "", 400}, {demo, operatorBase, "other", 400}, {demo, "", "", 200}, {demo, operatorBase + "/", "example", 200},
	} {
		s := OperatorRegistry{Config: tc.cfg}
		base, scope, code := s.target(tc.base, tc.scope)
		if code != tc.want || tc.cfg.BaseURL == operatorBase && code == 200 && (base != operatorBase || scope != "example") {
			t.Fatal(tc, code, base, scope)
		}
		c := s.runtime(base, scope, "fp", true)
		if !c.Enabled || !c.Confirmed || c.TrustOnFirstUse || c.ExpectedFingerprint != "fp" {
			t.Fatal("runtime flags")
		}
	}
	if _, code := (OperatorRegistry{}).inspectLive(t.Context(), operatorBase, "example", ""); code != 502 {
		t.Fatal(code)
	}
}

func registrationDraft() bson.M {
	return bson.M{"baseUrl": operatorBase, "registryScope": "example", "registryKeyId": "key", "registryPublicKeyFingerprint": "fp", "protocolVersion": "v1", "tokenHash": crypto.SHA256([]byte("secret")), "expiresAt": util.ISO(time.Now().Add(time.Hour))}
}
func TestRegistryInspection(t *testing.T) {
	ctx := t.Context()
	ok, fail, none := testdb.Written(1), testdb.Failure(), opRows()
	e := &enrollmentStub{}
	s, db := registrationDB(t, e, fail, none, fail, none, ok, opRows(registeredOperator()), ok)
	if _, code := s.Inspect(ctx, RegistryRequest{}); code != 400 {
		t.Fatal(code)
	}
	q := RegistryRequest{BaseURL: operatorBase}
	e.inspectErr = registry.ErrTrust
	if _, code := s.Inspect(ctx, q); code != 502 {
		t.Fatal(code)
	}
	e.inspectErr = nil
	for _, want := range []int{503, 503, 200, 200} {
		out, code := s.Inspect(ctx, q)
		if code != want {
			t.Fatal(out, code)
		}
		if code == 200 {
			token := out["inspectionToken"].(string)
			raw := db.Commands[len(db.Commands)-1]
			if !strings.HasPrefix(token, "inspection_") || strings.Contains(raw.String(), token) || !strings.Contains(raw.String(), crypto.SHA256([]byte(token))) {
				t.Fatal("inspection token storage")
			}
		}
	}
	if e.closed != 5 {
		t.Fatal(e.closed)
	}
}
func TestRegistryConfirmation(t *testing.T) {
	ctx := t.Context()
	ok, fail := testdb.Written(1), testdb.Failure()
	q := RegistryRequest{InspectionToken: " secret "}
	s, _ := registrationDB(t, &enrollmentStub{}, fail, opRows())
	if _, code := s.Confirm(ctx, q); code != 503 {
		t.Fatal(code)
	}
	if _, code := s.Confirm(ctx, RegistryRequest{}); code != 409 {
		t.Fatal(code)
	}
	for _, tc := range []struct {
		field, value string
		want         int
	}{
		{"tokenHash", "bad", 409}, {"expiresAt", "?", 409}, {"expiresAt", "2020-01-01T00:00:00Z", 409}, {"baseUrl", "bad", 502}, {"registryKeyId", "different", 409}, {"protocolVersion", "v2", 409},
	} {
		d := registrationDraft()
		d[tc.field] = tc.value
		s, _ := registrationDB(t, &enrollmentStub{}, opRows(bson.M{"draftInspection": d}))
		if _, code := s.Confirm(ctx, q); code != tc.want {
			t.Fatal(tc, code)
		}
	}
	draft := registrationDraft()
	row := opRows(bson.M{"draftInspection": draft})
	incompatible := opRows(bson.M{"draftInspection": draft, "selection": bson.M{}, "registrationRequest": bson.M{}})
	e := &enrollmentStub{inspectErr: registry.ErrState}
	s, _ = registrationDB(t, e, row, incompatible, row, fail, row, ok, opRows())
	if _, code := s.Confirm(ctx, q); code != 502 {
		t.Fatal(code)
	}
	e.inspectErr = nil
	for _, want := range []int{409, 503, 200} {
		out, code := s.Confirm(ctx, q)
		if code != want || code == 200 && (out["lifecycle"] != "CONFIGURED" || out["draftInspection"] != nil) {
			t.Fatal(out, code)
		}
	}
	if !compatible(bson.M{"selection": draft}, draft) || !compatible(bson.M{"selection": draft, "enrollment": bson.M{}}, draft) {
		t.Fatal("compatible registry rejected")
	}
}

func TestRegistryStatus(t *testing.T) {
	ctx := t.Context()
	e := &enrollmentStub{state: "READY"}
	row := registeredOperator()
	row["draftInspection"] = registrationDraft()
	row["lastError"] = bson.M{"code": "REGISTRY_UNAVAILABLE"}
	endpoints := opRows(registrationDraft(), bson.M{"baseUrl": operatorBase, "registryScope": "other"}, bson.M{"baseUrl": "other"})
	s, _ := registrationDB(t, e, testdb.Failure(), opRows(), testdb.Failure(), opRows(), endpoints, opRows(row), endpoints, endpoints)
	for _, want := range []int{503, 503, 200} {
		if _, code := s.Status(ctx); code != want {
			t.Fatal(code)
		}
	}
	s.Config.Demo = true
	out, code := s.Status(ctx)
	if code != 200 || out["mode"] != "DEMO" || out["registryOptions"].([]bson.M)[0]["selected"] != true || nested(out, "lastError")["message"] != "Unavailable" {
		t.Fatal(out, code)
	}
	row["lastError"] = bson.M{"code": "other", "message": "fallback"}
	if out, code := s.status(ctx, row); code != 200 || nested(out, "lastError")["message"] != "fallback" {
		t.Fatal(out, code)
	}
}

func TestRegistrySynchronize(t *testing.T) {
	ctx := t.Context()
	ok, fail := testdb.Written(1), testdb.Failure()
	for _, tc := range []struct {
		name   string
		e      enrollmentStub
		row    bson.M
		reason string
	}{
		{"incomplete", enrollmentStub{state: "INCOMPLETE"}, bson.M{}, "NODE_IDENTITY_INCOMPLETE"},
		{"lost node", enrollmentStub{state: "MISSING"}, bson.M{"nodeIdentity": bson.M{}}, "NODE_IDENTITY_MISSING"},
		{"lost enrollment", enrollmentStub{state: "MISSING"}, bson.M{"enrollment": bson.M{}}, "NODE_IDENTITY_MISSING"},
		{"init", enrollmentStub{state: "MISSING", initErr: registry.ErrNode}, bson.M{}, "NODE_IDENTITY_INVALID"},
		{"changed", enrollmentStub{state: "READY"}, bson.M{"nodeIdentity": bson.M{"publicKeyFingerprint": "other"}}, "NODE_IDENTITY_CHANGED"},
		{"client", enrollmentStub{state: "READY", clientErr: registry.ErrInput}, bson.M{"audit": bson.M{}, "nodeIdentity": bson.M{"publicKeyFingerprint": "node"}}, "REGISTRY_UNAVAILABLE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := registrationDB(t, &tc.e, ok, ok)
			if v, code := s.synchronize(ctx, tc.row); v != nil || code != 200 || nested(tc.row, "lastError")["code"] != tc.reason {
				t.Fatal(v, code, tc.row)
			}
		})
	}
	for err, want := range map[error]string{registry.ErrMissingState: "LOCAL_STATE_MISSING", registry.ErrState: "LOCAL_STATE_INVALID", registry.ErrTrust: "REGISTRY_IDENTITY_CHANGED", registry.ErrNode: "NODE_IDENTITY_INVALID", registry.ErrProtocol: "REGISTRY_UNAVAILABLE"} {
		e := &enrollmentStub{state: "MISSING", enrollErr: err}
		s, _ := registrationDB(t, e, ok, ok, ok)
		r := bson.M{}
		if out, code := s.synchronize(ctx, r); out != nil || code != 200 || e.closed != 1 || nested(r, "lastError")["code"] != want || nested(r, "lastError")["retryable"] != (want == "REGISTRY_UNAVAILABLE") {
			t.Fatal(out, code, r)
		}
	}
	s, _ := registrationDB(t, &enrollmentStub{state: "READY"}, ok, fail)
	if _, code := s.synchronize(ctx, bson.M{}); code != 503 {
		t.Fatal(code)
	}
}

func TestOperatorRegister(t *testing.T) {
	ctx := t.Context()
	ok, fail, none := testdb.Written(1), testdb.Failure(), opRows()
	for _, q := range []RegistryRequest{{}, {RegistryBaseURL: operatorBase}, {RegistryBaseURL: "bad", ExpectedRegistryScope: "example"}} {
		if _, code := (OperatorRegistry{}).Register(ctx, q); code != 400 {
			t.Fatal(q, code)
		}
	}
	q := RegistryRequest{RegistryBaseURL: operatorBase, ExpectedRegistryScope: "example"}
	for _, tc := range []struct {
		name    string
		e       enrollmentStub
		steps   []bson.D
		want    int
		created bool
	}{
		{"inspection", enrollmentStub{inspectErr: registry.ErrTrust}, nil, 502, false},
		{"load", enrollmentStub{}, []bson.D{fail}, 503, false},
		{"changed", enrollmentStub{}, []bson.D{opRows(registeredOperator())}, 409, false},
		{"save", enrollmentStub{}, []bson.D{none, fail}, 503, false},
		{"status", enrollmentStub{state: "MISSING"}, []bson.D{none, ok, ok, ok, fail}, 503, false},
		{"unavailable", enrollmentStub{state: "INCOMPLETE"}, []bson.D{none, ok, ok, none}, 200, false},
		{"enrolled", enrollmentStub{state: "MISSING"}, []bson.D{none, ok, ok, ok, none}, 200, true},
		{"duplicate", enrollmentStub{state: "READY", duplicate: true}, []bson.D{none, ok, ok, ok, none}, 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := registrationDB(t, &tc.e, tc.steps...)
			out, code := s.Register(ctx, q)
			if code != tc.want || len(db.Commands) != len(tc.steps) || code == 200 && out["created"] != tc.created {
				t.Fatal(out, code, len(db.Commands))
			}
			if tc.created && (nested(out, "leaderboardEntry")["rowId"] != "deploy" || nested(out, "status")["lifecycle"] != "REGISTERED") {
				t.Fatal(out)
			}
		})
	}
}

func TestOperatorRetry(t *testing.T) {
	ctx := t.Context()
	fail, ok, none := testdb.Failure(), testdb.Written(1), opRows()
	row := func(state string, req bson.M) bson.D {
		return opRows(bson.M{"enabled": true, "lifecycle": state, "selection": registrationDraft(), "registrationRequest": req})
	}
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{fail}, 503}, {[]bson.D{none}, 409}, {[]bson.D{opRows(bson.M{"enabled": true})}, 409},
		{[]bson.D{row("REGISTERED", nil), none}, 200}, {[]bson.D{row("CONFIGURED", nil)}, 409}, {[]bson.D{row("ERROR", nil)}, 409},
		{[]bson.D{row("REGISTERING", registrationDraft()), fail}, 503},
		{[]bson.D{row("ERROR", registrationDraft()), ok, ok, ok, none}, 200},
	} {
		s, db := registrationDB(t, &enrollmentStub{state: "READY"}, tc.steps...)
		if out, code := s.Retry(ctx); code != tc.want || len(db.Commands) != len(tc.steps) {
			t.Fatal(out, code, len(db.Commands))
		}
	}
}
