package service

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/registry"
	"github.com/fssrepository/myscoutee-backend/go/domain/registry/config"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/domain/platform/dto"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type fakeNetwork struct {
	operatorNetwork
	closed                                               int
	verifyErr, requestErr, claimErr, rowsErr, archiveErr error
	claims                                               []registry.ClaimStatus
	page                                                 registry.LeaderboardPage
	outcome                                              registry.ActionOutcome
	current, old                                         *p.LeaderboardRowDto
	action                                               p.OperatorActionRequest
	query                                                p.SettlementQueryRequest
}

func (n *fakeNetwork) Close()                                               { n.closed++ }
func (n *fakeNetwork) Scope() string                                        { return "example" }
func (n *fakeNetwork) DeploymentID() string                                 { return "deploy" }
func (n *fakeNetwork) VerifyReporting(string, string, string, string) error { return n.verifyErr }
func (n *fakeNetwork) Leaderboard(context.Context, registry.LeaderboardQuery) (*registry.LeaderboardPage, error) {
	return &n.page, n.requestErr
}
func (n *fakeNetwork) Apply(_ context.Context, q p.OperatorActionRequest) (*registry.ActionOutcome, error) {
	n.action = q
	return &n.outcome, n.requestErr
}
func (n *fakeNetwork) Announcements(context.Context, registry.AnnouncementQuery) (*dto.OperatorAnnouncementPageDTO, error) {
	return &dto.OperatorAnnouncementPageDTO{NextCursor: "next"}, n.requestErr
}
func (n *fakeNetwork) Settlements(_ context.Context, q p.SettlementQueryRequest) (p.SettlementQueryResponse, error) {
	n.query = q
	return p.SettlementQueryResponse{Items: []p.SettlementHistoryItem{{SettlementID: "s"}}}, n.requestErr
}
func (n *fakeNetwork) ClaimStatus(context.Context) (*registry.ClaimStatus, error) {
	if len(n.claims) == 0 {
		return nil, n.claimErr
	}
	v := n.claims[0]
	n.claims = n.claims[1:]
	return &v, nil
}
func (n *fakeNetwork) ClaimedRows(context.Context, string, string) (*p.LeaderboardRowDto, *p.LeaderboardRowDto, error) {
	return n.current, n.old, n.rowsErr
}
func (n *fakeNetwork) Archive(p.OperatorActionReceipt, string, string) (*registry.BindingArchive, error) {
	return &registry.BindingArchive{}, n.archiveErr
}

func registeredOperator() bson.M {
	return bson.M{"version": int64(1), "enabled": true, "lifecycle": "REGISTERED", "selection": bson.M{"baseUrl": "https://example.test", "registryScope": "example"}, "enrollment": bson.M{"deploymentCode": "deploy"}, "nodeIdentity": bson.M{"state": "READY"}}
}
func operatorDB(t *testing.T, n operatorNetwork, steps ...bson.D) (OperatorRegistry, *testdb.Mock) {
	t.Helper()
	db := testdb.Offline(t, steps...)
	s := OperatorRegistry{Actor: "operator", DB: db.DB, Config: config.Registry{OutboundAllowed: true, RequestTimeout: time.Second}}
	if n != nil {
		s.openNetwork = func(c config.Registry, id string) (operatorNetwork, error) {
			if c.Scope != n.Scope() || id != n.DeploymentID() || !c.Enabled || c.TrustOnFirstUse {
				t.Fatal(c.Scope, id)
			}
			return n, nil
		}
	}
	return s, db
}

func TestOperatorNetworkStatus(t *testing.T) {
	for err, want := range map[error]int{nil: 200, registry.ErrInput: 400, registry.ErrTrust: 500, &registry.HTTPError{Status: 409}: 409, &registry.HTTPError{Status: 418}: 502, errors.New("offline"): 502} {
		if got := networkStatus(err); got != want {
			t.Fatal(err, got)
		}
	}
	s := OperatorRegistry{Config: config.Registry{OutboundAllowed: true}}
	for _, change := range []func(bson.M){
		func(r bson.M) { r["enabled"] = false }, func(r bson.M) { r["lifecycle"] = "ERROR" }, func(r bson.M) { delete(r, "selection") }, func(r bson.M) { delete(r, "enrollment") },
		func(r bson.M) { nested(r, "selection")["baseUrl"] = "bad" }, func(r bson.M) { nested(r, "selection")["registryScope"] = "" },
	} {
		row := registeredOperator()
		change(row)
		if n, code := s.networkFor(row, false); n != nil || code != 409 {
			t.Fatal(row, code)
		}
	}
	s.Config.OutboundAllowed = false
	if _, code := s.networkFor(registeredOperator(), true); code != 409 {
		t.Fatal(code)
	}
}

func TestReportingReadiness(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		want  string
		key   string
		value any
	}{
		{"REGISTRY_NOT_CONFIGURED", "version", nil}, {"REGISTRY_DISABLED", "enabled", false}, {"DEPLOYMENT_NOT_REGISTERED", "lifecycle", "ERROR"}, {"DEPLOYMENT_NOT_REGISTERED", "selection", nil}, {"DEPLOYMENT_NOT_REGISTERED", "nodeIdentity", nil}, {"DEPLOYMENT_NOT_REGISTERED", "enrollment", nil},
	} {
		r := registeredOperator()
		r[tc.key] = tc.value
		s, _ := operatorDB(t, nil, opRows(r))
		if n, got := s.reporting(ctx); got != tc.want || n != nil {
			t.Fatal(tc, got)
		}
	}
	row := opRows(registeredOperator())
	s, _ := operatorDB(t, nil, testdb.Failure(), row, row)
	if _, got := s.reporting(ctx); got != "REGISTRY_READ_FAILED" {
		t.Fatal(got)
	}
	s.Config.OutboundAllowed = false
	if _, got := s.reporting(ctx); got != "REGISTRY_OUTBOUND_DISABLED" {
		t.Fatal(got)
	}
	s.Config.OutboundAllowed = true
	if _, got := s.reporting(ctx); got != "REGISTRY_EVIDENCE_INVALID" {
		t.Fatal(got)
	}
	n := &fakeNetwork{verifyErr: registry.ErrState}
	s, _ = operatorDB(t, n, row)
	if _, got := s.reporting(ctx); got != "REGISTRY_EVIDENCE_INVALID" || n.closed != 1 {
		t.Fatal(got, n.closed)
	}
}

func TestOperatorNetworkViews(t *testing.T) {
	ctx := t.Context()
	row, fail := opRows(registeredOperator()), testdb.Failure()
	n := &fakeNetwork{requestErr: registry.ErrInput}
	s, _ := operatorDB(t, n, fail, fail, fail, row, row, row, row, row, row, row)
	views := []func() (bson.M, int){
		func() (bson.M, int) { return s.Leaderboard(ctx, registry.LeaderboardQuery{}) },
		func() (bson.M, int) { return s.ApplyAction(ctx, p.OperatorActionRequest{Action: "test"}) },
		func() (bson.M, int) { return s.Announcements(ctx, registry.AnnouncementQuery{}) },
	}
	for _, want := range []int{503, 400} {
		for _, view := range views {
			if out, code := view(); code != want || out != nil {
				t.Fatal(code, out)
			}
		}
	}
	n.requestErr = nil
	n.page = registry.LeaderboardPage{View: "all", Rows: []p.LeaderboardRowDto{{RowID: "r"}}}
	if out, code := views[0](); code != 200 || out["items"].([]bson.M)[0]["rowId"] != "r" {
		t.Fatal(out, code)
	}
	n.page = registry.LeaderboardPage{Group: "g", Deployments: []p.LeaderboardDeploymentDto{{DeploymentID: "d"}}}
	if out, code := views[0](); code != 200 || out["items"].([]bson.M)[0]["deploymentId"] != "d" {
		t.Fatal(out, code)
	}
	if out, code := views[1](); code != 200 || n.action.Action != "test" || out["duplicate"] != false {
		t.Fatal(out, code)
	}
	if out, code := views[2](); code != 200 || out["nextCursor"] != "next" || n.closed != 7 {
		t.Fatal(out, code, n.closed)
	}
}

func TestOperatorSettlements(t *testing.T) {
	ctx := t.Context()
	for _, q := range []url.Values{{"includeSuperseded": {"?"}}, {"limit": {"err"}}, {"limit": {"0"}}} {
		if _, code := (OperatorRegistry{}).Settlements(ctx, q); code != 400 {
			t.Fatal(q, code)
		}
	}
	row := opRows(registeredOperator())
	s, _ := operatorDB(t, nil, opRows(), row)
	for _, want := range []int{409, 503} {
		if _, code := s.Settlements(ctx, nil); code != want {
			t.Fatal(code)
		}
	}
	n := &fakeNetwork{}
	s, _ = operatorDB(t, n, row, row, row, row, row)
	q := url.Values{"includeSuperseded": {"YES"}, "limit": {"3"}}
	for err, want := range map[error]int{registry.ErrState: 502, &registry.HTTPError{Status: 300}: 502, &registry.HTTPError{Status: 401}: 409, &registry.HTTPError{Status: 503}: 502, nil: 200} {
		n.requestErr = err
		got, code := s.Settlements(ctx, q)
		if code != want || !n.query.IncludeSuperseded || n.query.Limit != 3 || code == 200 && got["items"].([]bson.M)[0]["settlementId"] != "s" {
			t.Fatal(got, code, err)
		}
	}
}
