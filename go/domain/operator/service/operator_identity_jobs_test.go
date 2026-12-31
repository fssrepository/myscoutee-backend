package service

import (
	"context"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fssrepository/myscoutee-backend/go/domain/registry"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestPrepareIdentityBatch(t *testing.T) {
	ctx := t.Context()
	none, fail, ok := opRows(), testdb.Failure(), testdb.Written(1)
	profiles := opRows(bson.M{"userId": "u", "email": "u@example.test"})
	consent := userConsent()
	consent["_id"] = "u"
	evidence := opRows(consent)
	states := opRows(activeIdentity())
	for _, tc := range []struct {
		name   string
		steps  []bson.D
		failed bool
	}{
		{"profiles", []bson.D{fail}, true}, {"none", []bson.D{none}, false}, {"evidence", []bson.D{profiles, fail}, true},
		{"decode", []bson.D{profiles, evidence}, true}, {"cursor", []bson.D{profiles, badOperatorCursor(), fail, ok}, true},
		{"states", []bson.D{profiles, evidence, fail}, true}, {"blank", []bson.D{opRows(bson.M{}), evidence, none}, true},
		{"no revision", []bson.D{profiles, none, none}, true}, {"no version", []bson.D{profiles, opRows(bson.M{"_id": "u", "revisionId": "r"}), none}, true},
		{"no date", []bson.D{profiles, opRows(bson.M{"_id": "u", "revisionId": "r", "revisionVersion": 1}), none}, true},
		{"email", []bson.D{opRows(bson.M{"userId": "u"}), evidence, none}, true},
		{"link", []bson.D{profiles, evidence, opRows(bson.M{"localUserId": "u"})}, true}, {"linked", []bson.D{profiles, evidence, states}, false},
	} {
		n := newIdentityNetwork()
		s, db := operatorDB(t, n, tc.steps...)
		if tc.name == "decode" {
			rejectOperatorDocument(&s, 1)
		}
		if err := s.prepareIdentityLinks(ctx, n, n.key, identityMonth, []string{"u", "u"}); (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.name, err, len(db.Commands))
		}
	}
	ids := make([]string, 1024)
	for i := range ids {
		ids[i] = strconv.Itoa(i)
	}
	n := newIdentityNetwork()
	s, db := operatorDB(t, n, fail, none)
	for _, want := range []bool{true, false} {
		if err := s.prepareIdentityLinks(ctx, n, n.key, identityMonth, ids); (err != nil) != want {
			t.Fatal(err)
		}
	}
	if len(db.Commands) != 2 {
		t.Fatal(len(db.Commands))
	}
}

func TestIdentityRetries(t *testing.T) {
	ctx := t.Context()
	n := newIdentityNetwork()
	for _, tc := range []struct {
		steps          []bson.D
		decode, failed bool
	}{
		{[]bson.D{testdb.Failure()}, false, true},
		{[]bson.D{badOperatorCursor(), testdb.Failure(), testdb.Written(1)}, false, true},
		{[]bson.D{opRows(activeIdentity()), opRows()}, true, false},
		{[]bson.D{opRows(activeIdentity()), opRows()}, false, false},
	} {
		s, db := operatorDB(t, n, tc.steps...)
		if tc.decode {
			rejectOperatorDocument(&s, 0)
		}
		if err := s.retryIdentityLinks(ctx, n); (err != nil) != tc.failed || len(db.Commands) != len(tc.steps) {
			t.Fatal(err, len(db.Commands))
		}
		if !tc.failed && !db.Commands[1].Lookup("filter", "purgeRequested").Boolean() {
			t.Fatal(db.Commands)
		}
	}
}

type cancellingNetwork struct {
	*identityNetwork
	cancel context.CancelFunc
}

func (n cancellingNetwork) CurrentIdentityKey(context.Context) (*registry.IdentityKey, error) {
	n.cancel()
	return nil, registry.ErrTrust
}
func TestIdentitySchedule(t *testing.T) {
	for _, topic := range []string{"GLOBAL_IDENTITY_REPORTER", "GLOBAL_IDENTITY_LINK_RETRY"} {
		t.Setenv("OPERATOR_"+topic+"_INITIAL_DELAY_MS", "")
		t.Setenv("OPERATOR_"+topic+"_DELAY_MS", "")
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		real, demo := testdb.Offline(t, opRows(), opRows()), testdb.Offline(t, opRows(), opRows())
		StartIdentityJobs(ctx, real.DB, demo.DB)
		time.Sleep(121 * time.Second)
		cancel()
		synctest.Wait()
		if len(real.Commands) != 2 || len(demo.Commands) != 2 {
			t.Fatal(len(real.Commands), len(demo.Commands))
		}
	})
	for _, mode := range []string{"cancel", "fail", "success"} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			n := newIdentityNetwork()
			var network operatorNetwork = n
			if mode == "cancel" {
				network = cancellingNetwork{n, cancel}
			}
			if mode == "fail" {
				n.keyErr = registry.ErrState
			}
			row, none := opRows(registeredOperator()), opRows()
			s, db := operatorDB(t, network, row, none, none, row, none, none)
			startIdentityJobs(ctx, []OperatorRegistry{s})
			time.Sleep(121 * time.Second)
			cancel()
			synctest.Wait()
			want := 4
			if mode == "success" {
				want = 6
			}
			if n.closed != 2 || len(db.Commands) != want {
				t.Fatal(mode, n.closed, len(db.Commands))
			}
		})
	}
}
