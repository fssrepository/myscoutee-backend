package service

import (
	"errors"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/domain/affinity/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestAdminParamFields(t *testing.T) {
	labels := paramLabels{"admin.params.rule": "Rule", "admin.params.group.traits": "Traits"}
	cfg := labels.config(nil, "g")
	if at(cfg, "distance.strategy") != "linear" || at(cfg, "rating.singleMutual.multiplier") != 10. || section("other").key != "matching" || groupSegment("userID 2-FAé") != "user.id.2.fa" {
		t.Fatal("defaults")
	}
	cfg["profileRules"] = bson.A{bson.M{}, nil}
	cfg["impressionRules"] = bson.A{bson.M{"field": "vibe"}}
	profile := section(" PROFILE ")
	fields := labels.fields(profile, cfg)
	if fields[0]["label"] != "Rule 1" || fields[2]["group"] != "Traits" {
		t.Fatal(fields[:3])
	}
	if !applySection(profile, cfg, []dto.AdminParamField{{Key: "profileRules.0", NumberValue: new(3.)}, {Key: "profileRules.1", NumberValue: new(4.)}, {Key: "absolute.user.height", NumberValue: new(7.)}, {Key: "absolute.user.age"}}) {
		t.Fatal("profile")
	}
	if cfg["profileRules"].(bson.A)[0].(bson.M)["multiplier"] != 3. || at(cfg, "absolute.user.height.multiplier") != 7. {
		t.Fatal("weights")
	}
	if !applySection(section("jobs"), cfg, []dto.AdminParamField{{Key: "jobs.policy.autoInviterScope", TextValue: "override"}, {Key: "jobs.process.accountPurgeWindowDays", NumberValue: new(400.)}}) || at(cfg, "jobs.accountPurgeWindowDays") != int32(365) || at(cfg, "jobs.policy.autoInviterScope") != nil {
		t.Fatal("job limits")
	}
	if !applySection(section("discovery"), cfg, []dto.AdminParamField{{Key: "distance.strategy", TextValue: " Bucketed "}}) || at(cfg, "distance.strategy") != "bucketed" {
		t.Fatal("strategy")
	}
	existing := labels.config(cfg, "g")
	if at(existing, "jobs.accountPurgeWindowDays") != int32(365) {
		t.Fatal("reset stored setting")
	}
}

func paramRows() bson.D {
	return rateRows(bson.M{
		"current":  bson.A{bson.M{"latest": int32(4), "row": bson.M{"version": int32(4), "changedSection": "matching", "rating": bson.M{"singleMutual": bson.M{"multiplier": 1.}}}}},
		"selected": bson.A{bson.M{"version": int32(2), "rating": bson.M{"singleMutual": bson.M{"multiplier": 8.}}}},
		"changes": bson.A{
			bson.M{"_id": "", "row": bson.M{"version": int32(1)}},
			bson.M{"_id": "matching", "row": bson.M{"version": int32(3)}},
			bson.M{"_id": "matching", "row": bson.M{"version": int32(4)}},
			bson.M{"_id": "matching", "row": bson.M{"version": int32(2)}},
		}})
}

func TestAdminParamHistory(t *testing.T) {
	labels := paramLabels{"admin.params.summary.updated.matching": "Updated matching parameters.", "admin.params.summary.initial.seed": "Initial", "admin.params.summary.version": "Version {version}"}
	for _, tc := range []struct {
		row  bson.M
		want string
	}{
		{bson.M{"changedSection": "matching"}, "admin.params.summary.updated.matching"}, {bson.M{"changeSummary": "Initial"}, "admin.params.summary.initial.seed"},
		{bson.M{"changeSummary": "custom"}, ""}, {bson.M{}, ""},
	} {
		if got := labels.describe(tc.row, "matching", "now"); got["summaryKey"] != tc.want {
			t.Fatal(got)
		}
	}
	broken := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"ns": "test.affinityConfigs", "id": int64(1), "firstBatch": bson.A{}}}}
	fail, none := testdb.Failure(), rateRows()
	history := rateRows(bson.M{"version": 3, "changedSection": "seed"}, bson.M{"version": 2, "changedSection": "matching"})
	for _, tc := range []struct {
		action string
		steps  []bson.D
		want   int
	}{
		{"history", []bson.D{fail}, 500}, {"history", []bson.D{none, fail}, 500}, {"history", []bson.D{none, none}, 200}, {"history", []bson.D{history}, 200},
		{"read", []bson.D{broken, fail, testdb.Written(1)}, 500}, {"read", []bson.D{rateRows(bson.M{"current": "wrong"})}, 500},
		{"read", []bson.D{paramRows()}, 200}, {"read", []bson.D{none}, 200},
	} {
		svc := AdminParams{DB: testdb.Offline(t, tc.steps...).DB, Labels: labels}
		result, status := svc.Execute(t.Context(), tc.action, dto.AdminParamsRequest{SectionKey: "matching"})
		if status != tc.want {
			t.Fatal(tc.action, status)
		}
		if tc.action == "history" && status == 200 {
			versions := result["versions"].([]bson.M)
			if versions[len(versions)-1]["active"] != true {
				t.Fatal("active history version")
			}
		}
	}
}

func TestAdminParamSaveAndRevert(t *testing.T) {
	fail, none, ok := testdb.Failure(), rateRows(), testdb.Written(1)
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"new", 200}, {"conflict", 409}, {"write", 500}, {"retire", 500}, {"enqueue", 500}, {"notify", 500}, {"save", 200}, {"strategy", 400},
		{"zero", 200}, {"absent", 200}, {"current", 200}, {"revert", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			action := "save"
			req := dto.AdminParamsRequest{SectionKey: "matching", AdminUserID: "admin"}
			steps := []bson.D{paramRows(), ok, ok}
			switch tc.name {
			case "new":
				steps = []bson.D{none}
			case "save":
				req.Summary = "Custom"
			case "conflict":
				steps[1] = testdb.DuplicateKey()
			case "write":
				steps[1] = fail
			case "retire":
				steps[2] = fail
			case "enqueue":
				steps = append(steps, fail)
			case "strategy":
				req.SectionKey = "discovery"
				req.Fields = []dto.AdminParamField{{Key: "distance.strategy", TextValue: "bad"}}
			case "zero", "absent", "current", "revert":
				action = "revert"
				req.Version = 2
				if tc.name == "zero" {
					req.Version = 0
				}
				if tc.name == "absent" {
					steps[0] = none
				}
				if tc.name == "current" {
					req.Version = 4
				}
			}
			db := ratingDB(t, steps...)
			svc := AdminParams{DB: db.DB, Group: new("group"), Labels: paramLabels{"admin.params.summary.reverted": "Revert {section} {version}", "admin.params.section.matching": "Matching"}}
			var recorded, notified int32
			if tc.name != "new" {
				svc.Record = func(part, kind string, version int32) {
					if part != "matching" || kind != action {
						t.Fatal(part, kind)
					}
					recorded = version
				}
				svc.Notify = func(part, summary string, version int32) error {
					notified = version
					if tc.name == "notify" {
						return errors.New("notify")
					}
					return nil
				}
			}
			_, status := svc.Execute(t.Context(), action, req)
			if status != tc.status {
				t.Fatal(status, len(db.Commands))
			}
			if tc.name == "revert" || tc.name == "save" {
				if recorded != 5 || notified != 5 || db.Commands[2].Lookup("updates", "0", "q", "version", "$lt").AsInt64() != 5 {
					t.Fatal(recorded, notified)
				}
				doc := db.Commands[1].Lookup("documents", "0").Document()
				if tc.name == "revert" && (doc.Lookup("rating", "singleMutual", "multiplier").Double() != 8 || doc.Lookup("changeSummary").StringValue() != "Revert Matching 2") {
					t.Fatal(doc)
				}
			} else if action == "revert" && len(db.Commands) != 1 {
				t.Fatal("no-op revert wrote a version")
			}
		})
	}
}
