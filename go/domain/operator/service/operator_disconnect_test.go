package service

import (
	"testing"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/registry"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestOperatorDisconnectWithoutBinding(t *testing.T) {
	ctx := t.Context()
	ok, none, fail := testdb.Written(1), opRows(), testdb.Failure()
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{fail}, 503},
		{[]bson.D{opRows(bson.M{"enrollment": bson.M{"deploymentCode": "deploy"}})}, 409},
		{[]bson.D{opRows(bson.M{"registrationRequest": bson.M{}})}, 409},
		{[]bson.D{opRows(bson.M{"lifecycle": "REGISTERED"})}, 409},
		{[]bson.D{opRows(bson.M{"lifecycle": "REGISTERING"})}, 409},
		{[]bson.D{opRows(bson.M{"lifecycle": "ERROR"})}, 409},
		{[]bson.D{none, fail}, 503}, {[]bson.D{none, ok, fail}, 503}, {[]bson.D{none, ok, none}, 200},
	} {
		s, db := registrationDB(t, &enrollmentStub{}, tc.steps...)
		if out, code := s.Disconnect(ctx); code != tc.want || len(db.Commands) != len(tc.steps) || code == 200 && out["leaderboardTotalDelta"] != 0 {
			t.Fatal(out, code, len(db.Commands))
		}
	}
	for _, err := range []error{nil, registry.ErrState} {
		s, _ := operatorDB(t, nil, fail)
		restored := false
		want := 503
		if err != nil {
			want = 500
		}
		code := s.saveDisconnect(ctx, bson.M{"audit": bson.M{}}, time.Now(), func() error { restored = true; return err })
		if code != want || !restored {
			t.Fatal(code, restored)
		}
	}
}
func TestDisconnectBoundDeployment(t *testing.T) {
	ctx := t.Context()
	ok, none, fail := testdb.Written(1), opRows(), testdb.Failure()
	row := opRows(registeredOperator())
	for _, tc := range []struct {
		name        string
		adjust      func(*fakeNetwork)
		steps       []bson.D
		want, delta int
	}{
		{"disabled", func(n *fakeNetwork) {}, nil, 502, 0},
		{"claim", func(n *fakeNetwork) { n.claims = nil; n.claimErr = registry.ErrState }, nil, 502, 0},
		{"apply", func(n *fakeNetwork) { n.requestErr = registry.ErrTrust }, nil, 502, 0},
		{"deployment", func(n *fakeNetwork) { n.outcome.Receipt.SubjectDeploymentID = "other" }, nil, 502, 0},
		{"claim state", func(n *fakeNetwork) { n.outcome.Receipt.ClaimState = "" }, nil, 502, 0},
		{"no group", func(n *fakeNetwork) { n.outcome.Receipt.GroupID = "" }, nil, 502, 0},
		{"different group", func(n *fakeNetwork) { n.outcome.Receipt.GroupID = "other" }, nil, 502, 0},
		{"rows", func(n *fakeNetwork) { n.rowsErr = registry.ErrTrust }, nil, 502, 0},
		{"archive", func(n *fakeNetwork) { n.archiveErr = registry.ErrState }, nil, 500, 0},
		{"cleanup", func(n *fakeNetwork) {}, []bson.D{ok, fail}, 503, 0},
		{"unclaimed", func(n *fakeNetwork) { n.claims[0] = registry.ClaimStatus{}; n.outcome.Receipt.GroupID = "" }, []bson.D{ok, ok, none}, 200, -1},
		{"former group", func(n *fakeNetwork) { n.claims[0].Claimed = false; n.outcome.Receipt.GroupID = "" }, []bson.D{ok, ok, none}, 200, -1},
		{"removed", func(n *fakeNetwork) {}, []bson.D{ok, ok, none}, 200, -1},
		{"retained", func(n *fakeNetwork) { n.current = &p.LeaderboardRowDto{RowID: "g"} }, []bson.D{ok, ok, none}, 200, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := &fakeNetwork{claims: []registry.ClaimStatus{activeClaim()}}
			n.outcome.Receipt = p.OperatorActionReceipt{SubjectDeploymentID: "deploy", ClaimState: "withdrawn", GroupID: "g"}
			tc.adjust(n)
			s, db := operatorDB(t, n, append([]bson.D{row}, tc.steps...)...)
			s.Config.OutboundAllowed = tc.name != "disabled"
			out, code := s.Disconnect(ctx)
			if code != tc.want || len(db.Commands) != len(tc.steps)+1 || code == 200 && (out["leaderboardTotalDelta"] != tc.delta || nested(out, "status")["enabled"] != false || n.action.Action != p.OperatorActionDeactivateDeployment) {
				t.Fatal(out, code, len(db.Commands))
			}
		})
	}
}
