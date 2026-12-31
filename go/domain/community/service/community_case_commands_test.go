package service

import (
	"math"
	"strings"
	"testing"

	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/community/dto"
	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestCaseOfferPolicies(t *testing.T) {
	good := &shared.PolicyItem{ID: new("id"), Title: new("terms"), Description: new("details"), Required: new(false)}
	if rows, ok := casePolicies([]*shared.PolicyItem{good}); !ok || rows[0].(bson.M)["required"] != false {
		t.Fatal(rows)
	}
	for _, items := range [][]*shared.PolicyItem{
		make([]*shared.PolicyItem, 101), {nil}, {{}}, {{ID: new(" ")}}, {{ID: new(strings.Repeat("x", 101))}}, {good, good},
		{{ID: good.ID}}, {{ID: good.ID, Title: good.Title}}, {{ID: good.ID, Title: good.Title, Description: good.Description}},
	} {
		if _, ok := casePolicies(items); ok {
			t.Fatal("invalid policies")
		}
	}
}

func TestCaseOfferAuthorizationAndEditing(t *testing.T) {
	c := CaseConversation{Base: groups.BaseIDs[1], Owner: "owner", Participants: []string{"owner", "provider"}}
	row := bson.M{"status": "open", "offers": bson.A{nil, bson.M{"id": "other"}}, "support": bson.A{bson.M{"accountId": "other"}, bson.M{"accountId": "provider", "status": "pending"}, bson.M{"accountId": "provider", "status": "accepted", "serviceId": "svc"}}}
	cmd := dto.CaseCommand{Action: "offer", Amount: new(5.0), Note: new("note"), Currency: "EUR"}
	if got := applyOffer(row, "outside", cmd, c); got != 403 {
		t.Fatal(got)
	}
	if got := applyOffer(row, "owner", cmd, c); got != 403 {
		t.Fatal(got)
	}
	if got := applyOffer(row, "provider", cmd, c); got != 200 {
		t.Fatal(got)
	}
	offer := row["offers"].(bson.A)[2].(bson.M)
	if offer["providerAccountId"] != "provider" || offer["serviceId"] != "svc" || offer["status"] != "pending" {
		t.Fatal(offer)
	}
	cmd.Action = "edit-offer"
	if code := applyOffer(row, "owner", cmd, c); code != 409 {
		t.Fatal(code)
	}
	if code := applyOffer(row, "provider", cmd, c); code != 403 {
		t.Fatal(code)
	}
	cmd.OfferID = documentID(offer)
	cmd.Amount = new(8.0)
	row["status"] = "closed"
	if code := applyOffer(row, "owner", cmd, c); code != 409 {
		t.Fatal(code)
	}
	row["status"] = "in-progress"
	if code := applyOffer(row, "owner", cmd, c); code != 200 || offer["amount"] != 8.0 {
		t.Fatal(code, offer)
	}
	cmd.Action = "accept-offer"
	if code := applyOffer(row, "provider", cmd, c); code != 403 {
		t.Fatal(code)
	}
	if code := applyOffer(row, "owner", cmd, c); code != 200 || offer["status"] != "accepted" {
		t.Fatal(code, offer)
	}
	row["status"] = "trash"
	if code := applyOffer(row, "owner", cmd, c); code != 409 {
		t.Fatal(code)
	}
	cmd.OfferID = "missing"
	if code := applyOffer(row, "owner", cmd, c); code != 409 {
		t.Fatal(code)
	}
}

func TestCaseOfferInput(t *testing.T) {
	c := CaseConversation{Base: groups.BaseIDs[1], Participants: []string{"p"}}
	row := bson.M{"status": "open", "support": bson.A{bson.M{"accountId": "p", "status": "accepted"}}}
	cmd := dto.CaseCommand{Action: "offer", Amount: new(5.0), Note: new(""), Currency: "EUR", WorkPolicy: new(""), RefundPolicy: new("")}
	large := new(strings.Repeat("x", 4001))
	for _, patch := range []func(*dto.CaseCommand){
		func(c *dto.CaseCommand) { c.Amount = nil }, func(c *dto.CaseCommand) { c.Amount = new(math.NaN()) }, func(c *dto.CaseCommand) { c.Amount = new(math.Inf(1)) },
		func(c *dto.CaseCommand) { c.Amount = new(-1.0) }, func(c *dto.CaseCommand) { c.Amount = new(100000001.0) },
		func(c *dto.CaseCommand) { c.Note = nil }, func(c *dto.CaseCommand) { c.Note = large }, func(c *dto.CaseCommand) { c.WorkPolicy = large }, func(c *dto.CaseCommand) { c.RefundPolicy = large },
		func(c *dto.CaseCommand) { c.Currency = "?" }, func(c *dto.CaseCommand) { c.WorkPolicies = []*shared.PolicyItem{nil} }, func(c *dto.CaseCommand) { c.RefundPolicies = []*shared.PolicyItem{nil} },
	} {
		invalid := cmd
		patch(&invalid)
		if code := applyOffer(row, "p", invalid, c); code != 400 || row["offers"] != nil {
			t.Fatal(code, invalid)
		}
	}
}

func TestCaseBoardCommands(t *testing.T) {
	c := CaseConversation{Base: groups.BaseIDs[1], Owner: "owner", Participants: []string{"owner"}}
	row := bson.M{"status": "open", "offers": bson.A{bson.M{"id": "o", "status": "accepted"}, bson.M{"id": "pending"}}}
	task := dto.BoardTask{ID: "first", Title: "Task", Description: new(""), Status: "todo", AssigneeAccountIDs: []string{"owner"}, DependsOnIDs: []string{}}
	cmd := dto.CaseCommand{Task: &task}
	if applyBoard(row, "other", cmd, c) != 403 || applyBoard(row, "owner", dto.CaseCommand{}, c) != 400 {
		t.Fatal("invalid board command")
	}
	row["status"] = "closed"
	if applyBoard(row, "owner", cmd, c) != 409 {
		t.Fatal("closed case")
	}
	row["status"] = "in-progress"
	if applyBoard(row, "owner", cmd, c) != 200 {
		t.Fatal("first task")
	}
	task.ID = "second"
	task.DependsOnIDs = []string{"first"}
	task.OfferIDs = []string{"o"}
	task.StartAtIso = new("2026-01-01T10:00:00Z")
	task.EndAtIso = new("2026-01-01T11:00:00Z")
	if applyBoard(row, "owner", cmd, c) != 200 {
		t.Fatal("dependent task")
	}
	c.Participants = nil
	if applyBoard(row, "owner", cmd, c) != 200 || len(row["boardTasks"].(bson.A)) != 2 {
		t.Fatal("preserve previous assignee")
	}
	task.ID = "first"
	task.DependsOnIDs = []string{"second"}
	if applyBoard(row, "owner", cmd, c) != 400 {
		t.Fatal("cycle")
	}
	del := dto.CaseCommand{Action: "delete-board-task", TaskID: "second"}
	if applyBoard(row, "owner", del, c) != 200 || row["boardTasks"].(bson.A)[1].(bson.M)["status"] != "deleted" {
		t.Fatal(row)
	}
	del.TaskID = "missing"
	if applyBoard(row, "owner", del, c) != 404 {
		t.Fatal("deleted missing task")
	}
}

func TestBoardRejectsInvalidTask(t *testing.T) {
	c := CaseConversation{Owner: "owner"}
	row := bson.M{"status": "open", "offers": bson.A{bson.M{"id": "o", "status": "accepted"}}}
	big := strings.Repeat("x", 4001)
	at := new("2026-01-01T10:00:00Z")
	for i, patch := range []func(*dto.BoardTask){
		func(v *dto.BoardTask) { v.ID = " " }, func(v *dto.BoardTask) { v.ID = big }, func(v *dto.BoardTask) { v.Title = " " }, func(v *dto.BoardTask) { v.Title = big },
		func(v *dto.BoardTask) { v.Description = nil }, func(v *dto.BoardTask) { v.Description = &big }, func(v *dto.BoardTask) { v.Status = "bad" },
		func(v *dto.BoardTask) { v.AssigneeAccountIDs = nil }, func(v *dto.BoardTask) { v.DependsOnIDs = nil }, func(v *dto.BoardTask) { v.AssigneeAccountIDs = make([]string, 101) },
		func(v *dto.BoardTask) { v.DependsOnIDs = make([]string, 201) }, func(v *dto.BoardTask) { v.OfferIDs = make([]string, 101) },
		func(v *dto.BoardTask) { v.AssigneeAccountIDs = []string{"other"} }, func(v *dto.BoardTask) { v.OfferIDs = []string{"o", "o"} },
		func(v *dto.BoardTask) { v.StartAtIso = new("bad") }, func(v *dto.BoardTask) { v.EndAtIso = at },
		func(v *dto.BoardTask) { v.StartAtIso = at; v.EndAtIso = new("bad") }, func(v *dto.BoardTask) { v.StartAtIso = at; v.EndAtIso = at },
		func(v *dto.BoardTask) { v.DependsOnIDs = []string{"missing"} },
	} {
		task := dto.BoardTask{ID: "a", Title: "task", Status: "done", Description: new(""), AssigneeAccountIDs: []string{}, DependsOnIDs: []string{}}
		patch(&task)
		if code := applyBoard(row, "owner", dto.CaseCommand{Task: &task}, c); code != 400 || row["boardTasks"] != nil {
			t.Fatal(i, code)
		}
	}
	if validTaskGraph(make(bson.A, 201)) || validTaskGraph(bson.A{bson.M{"id": "same"}, bson.M{"id": "same"}}) || validTaskGraph(bson.A{bson.M{"dependsOnIds": bson.A{1}}}) {
		t.Fatal("invalid graph")
	}
}
