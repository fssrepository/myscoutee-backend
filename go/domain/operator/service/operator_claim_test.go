package service

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/registry"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	p "github.com/fssrepository/myscoutee-registry/registry/protocol"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func activeClaim() registry.ClaimStatus {
	return registry.ClaimStatus{Claimed: true, Group: "g", Capability: "AVAILABLE", SubmittedAt: "at"}
}
func TestClaimSnapshot(t *testing.T) {
	ctx := t.Context()
	n := &fakeNetwork{}
	for _, v := range []registry.ClaimStatus{{}, {Claimed: true}, {Claimed: true, Group: "g"}, {Claimed: true, Group: "g", SubmittedAt: "at"}} {
		if r, code := (OperatorRegistry{}).loadSubmission(ctx, n, &v); code != 200 || r != nil {
			t.Fatal(v, code)
		}
	}
	v := activeClaim()
	for _, key := range []string{"schemaVersion", "registryScope", "deploymentId", "operatorGroupId", "submittedAt", ""} {
		doc := bson.M{"schemaVersion": 1, "registryScope": "example", "deploymentId": "deploy", "operatorGroupId": "g", "submittedAt": "at", "legalName": "Test"}
		delete(doc, key)
		s, _ := operatorDB(t, n, opRows(doc))
		r, code := s.loadSubmission(ctx, n, &v)
		want := 200
		if key == "schemaVersion" {
			want = 500
		}
		if code != want || (key == "") != (r != nil) || r != nil && r.LegalName != "Test" {
			t.Fatal(key, r, code)
		}
	}
}

func TestClaimOverview(t *testing.T) {
	ctx := t.Context()
	row, fail := opRows(registeredOperator()), testdb.Failure()
	n := &fakeNetwork{claimErr: registry.ErrInput, claims: []registry.ClaimStatus{activeClaim(), {}, {Claimed: true}, activeClaim(), activeClaim()}}
	s, _ := operatorDB(t, n, fail, row, fail, row, row, row, opRows(), row, opRows(), row)
	for i, want := range []int{503, 503, 200, 200, 200, 200, 400} {
		if i == 5 {
			n.current = &p.LeaderboardRowDto{ShareNumerator: "1", ShareDenominator: "4"}
		}
		result, code := s.ClaimOverview(ctx)
		if code != want || i == 5 && nested(result, "status")["sharePercent"] != 25.0 {
			t.Fatal(i, result, code)
		}
	}
}

func TestClaimMutation(t *testing.T) {
	ctx := t.Context()
	row, fail := opRows(registeredOperator()), testdb.Failure()
	req := &ClaimRequest{LegalName: "Company", AuthorityAttested: true}
	prev, active := activeClaim(), activeClaim()
	prev.Group = "old"
	leader := &p.LeaderboardRowDto{RowID: "g", ShareNumerator: "1", ShareDenominator: "2"}
	for _, tc := range []struct {
		name  string
		req   *ClaimRequest
		n     fakeNetwork
		steps []bson.D
		want  int
	}{
		{"settings", req, fakeNetwork{}, []bson.D{fail}, 503},
		{"read", nil, fakeNetwork{claimErr: registry.ErrInput}, []bson.D{row}, 400},
		{"no capability", nil, fakeNetwork{claims: []registry.ClaimStatus{{}}}, []bson.D{row}, 502},
		{"apply", req, fakeNetwork{requestErr: registry.ErrTrust}, []bson.D{row}, 500},
		{"reload", req, fakeNetwork{claimErr: registry.ErrInput}, []bson.D{row}, 400},
		{"unavailable", req, fakeNetwork{claims: []registry.ClaimStatus{{}}}, []bson.D{row}, 502},
		{"missing group", req, fakeNetwork{claims: []registry.ClaimStatus{{Capability: "AVAILABLE"}}}, []bson.D{row}, 502},
		{"rows", req, fakeNetwork{claims: []registry.ClaimStatus{active}, rowsErr: registry.ErrInput}, []bson.D{row}, 400},
		{"absent", req, fakeNetwork{claims: []registry.ClaimStatus{active}}, []bson.D{row}, 502},
		{"save", req, fakeNetwork{claims: []registry.ClaimStatus{active}, current: leader}, []bson.D{row, fail}, 503},
		{"read submission", nil, fakeNetwork{claims: []registry.ClaimStatus{prev, active}, current: leader}, []bson.D{row, fail}, 503},
		{"create", req, fakeNetwork{claims: []registry.ClaimStatus{active}, current: leader}, []bson.D{row, testdb.Written(1)}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := operatorDB(t, &tc.n, tc.steps...)
			result, code := s.ClaimMutation(ctx, tc.req, "token", "key", "avatar")
			if code != tc.want || len(db.Commands) != len(tc.steps) {
				t.Fatal(result, code, len(db.Commands))
			}
			if code == 200 && (tc.n.action.LegalName != "Company" || !tc.n.action.AuthorityAttested || db.Commands[1].Lookup("updates", "0", "u", "operatorGroupId").StringValue() != "g") {
				t.Fatal(tc.n.action, db.Commands)
			}
		})
	}
	for _, tc := range []struct {
		prior          registry.ClaimStatus
		old            *p.LeaderboardRowDto
		removed        []string
		delta, upserts int
	}{
		{active, nil, nil, 0, 1}, {prev, leader, nil, 0, 2}, {prev, nil, []string{"old"}, -1, 1}, {registry.ClaimStatus{Capability: "AVAILABLE"}, nil, []string{"deploy"}, -1, 1},
	} {
		n := &fakeNetwork{claims: []registry.ClaimStatus{tc.prior, active}, current: leader, old: tc.old}
		s, _ := operatorDB(t, n, row, opRows())
		out, code := s.ClaimMutation(ctx, nil, "token", "key", "")
		if code != 200 || n.action.ClientToken != "token" || out["leaderboardTotalDelta"] != tc.delta || len(out["leaderboardUpserts"].([]bson.M)) != tc.upserts || !slices.Equal(out["removedLeaderboardEntryIds"].([]string), tc.removed) {
			t.Fatal(out, code)
		}
	}
}
