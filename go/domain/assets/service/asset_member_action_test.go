package service

import (
	shared "github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"testing"
)

func assetAction(action string) dto.AssetMemberStatusChangeRequest {
	return dto.AssetMemberStatusChangeRequest{AssetID: "a", EventID: "e", SubEventID: "s", ActorUserID: "u", Action: action, PreviousManagerUserID: "past"}
}
func assignmentManagerRows(uid string) bson.D {
	return assetRows(bson.M{"assetSettingsByType": bson.M{"Transport": bson.M{"a": bson.M{"addedByUserId": uid}}}})
}

func TestAssetMemberActionGuards(t *testing.T) {
	ctx := t.Context()
	user := bson.M{"userId": "u"}
	q := assetAction("join")
	if _, _, code := assetWork(nil).MemberAction(ctx, nil, q); code != 403 {
		t.Fatal(code)
	}
	for _, field := range []string{"actor", "asset", "event", "stage", "action"} {
		bad := q
		want := 200
		switch field {
		case "actor":
			bad.ActorUserID = "other"
			want = 403
		case "asset":
			bad.AssetID = ""
		case "event":
			bad.EventID = ""
		case "stage":
			bad.SubEventID = ""
		case "action":
			bad.Action = "invalid"
		}
		if got, key, code := assetWork(nil).MemberAction(ctx, user, bad); got != nil || key != "" || code != want {
			t.Fatal(field, got, key, code)
		}
	}
	other := borrowRequest("u", "pending")
	other["booking"].(bson.M)["subEventId"] = "other"
	absent := assetRows(assetWithRequests(other, borrowRequest("v", "pending"), borrowRequest("u", "D"), bson.M{"requestKind": "manual"}))
	for _, tc := range []struct {
		action string
		steps  []bson.D
		want   int
		result bool
	}{
		{"join", []bson.D{testdb.Failure()}, 503, false}, {"join", []bson.D{assetRows()}, 200, false}, {"join", []bson.D{assetRows(bson.M{"status": "T"})}, 200, false},
		{"join", []bson.D{assetRows(assetWithRequests(borrowRequest("u", "pending")))}, 200, true},
		{"leave", []bson.D{absent}, 200, false}, {"join", []bson.D{absent, testdb.Failure()}, 503, false},
	} {
		got, key, code := assetWork(testdb.Offline(t, tc.steps...).DB).MemberAction(ctx, user, assetAction(tc.action))
		if (got != nil) != tc.result || key != "" || code != tc.want || got != nil && got.Status != "pending" {
			t.Fatal(got, key, code)
		}
	}
}

func TestAssetJoin(t *testing.T) {
	user := bson.M{"userId": "u"}
	q := assetAction("join")
	none, fail := assetRows(), testdb.Failure()
	vacant := assetRows(assetWithRequests())
	for _, name := range []string{"missing", "encoding", "user", "kind", "status", "scope", "duplicate"} {
		t.Run(name, func(t *testing.T) {
			req := &shared.AssetMemberRequest{ID: new("r"), UserID: new("u"), Booking: &shared.AssetRequestBooking{EventID: new("e"), SubEventID: new("s")}}
			asset := vacant
			switch name {
			case "missing":
				req = nil
			case "user":
				req.UserID = nil
			case "kind":
				req.RequestKind = "invite"
			case "status":
				req.Status = "accepted"
			case "scope":
				req.Booking.EventID = nil
			case "duplicate":
				asset = assetRows(assetWithRequests(borrowRequest("v", "pending")))
			}
			w := assetWork(testdb.Offline(t, asset, none).DB)
			if name == "encoding" {
				w.encodeDocument = failAssetDocument
			}
			q.Request = req
			if got, key, code := w.MemberAction(t.Context(), user, q); got != nil || code != 200 || key != "" {
				t.Fatal(got, key, code)
			}
		})
	}
	q.Request = &shared.AssetMemberRequest{ID: new("r"), UserID: new("u"), Booking: requestBooking(borrowRequest("u", "pending")["booking"].(bson.M))}
	steps := append([]bson.D{vacant, none, none, none, none}, borrowAccess()...)
	steps = append(steps, borrowingEvent())
	for _, tc := range []struct {
		name  string
		steps []bson.D
		code  int
	}{
		{"profile", []bson.D{vacant, none, fail}, 503}, {"score", []bson.D{vacant, none, assetRows(user), fail}, 503}, {"audience", []bson.D{vacant, none, none, fail}, 503},
		{"denied", []bson.D{vacant, none, none, none, none, none, none, none}, 200},
		{"write", append(steps[:len(steps):len(steps)], testdb.Failure()), 503}, {"payment", steps, 403}, {"refresh", steps, 503}, {"affinity", steps, 503}, {"notice", steps, 503}, {"join", steps, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := assetDB(t, tc.steps...)
			w := assetWork(db.DB)
			q.Request.Booking.PaymentSessionID = nil
			switch tc.name {
			case "payment":
				q.Request.Booking.PaymentSessionID = new("session")
			case "refresh":
				w.Refresh = failAssetRefresh
			case "affinity":
				failAssetCommand(db, "find", "affinityConfigs", 1)
			case "notice":
				failAssetCommand(db, "find", "activityMembers", 4)
			}
			got, key, code := w.MemberAction(t.Context(), user, q)
			if code != tc.code || (got != nil) != (tc.name == "join") || got != nil && (key != "asset.requests.changed" || got.PendingMemberDelta != 1 || got.Status != "pending") {
				t.Fatal(got, key, code, len(db.Commands))
			}
		})
	}
}

func TestLeaveAssignment(t *testing.T) {
	user := bson.M{"userId": "u"}
	allow, none, manager := accessRule("actorMatchesSubject"), assetRows(), assignmentManagerRows("u")
	accepted := borrowRequest("u", "accepted")
	pending := borrowRequest("u", "pending")
	other := borrowRequest("v", "accepted")
	other["id"] = "v"
	duplicate := borrowRequest("u", "accepted")
	duplicate["id"] = "second"
	for _, tc := range []struct {
		name    string
		asset   bson.M
		manager bson.D
		want    int
	}{
		{"pending", assetWithRequests(pending), none, 200}, {"accepted", assetWithRequests(accepted), none, 200},
		{"last manager", assetWithRequests(accepted), manager, 200}, {"removal error", assetWithRequests(accepted), manager, 503},
		{"others remain", assetWithRequests(accepted, other, duplicate), manager, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := []bson.D{assetRows(tc.asset), tc.manager, none}
			if tc.name != "others remain" {
				steps = append(steps, none, none)
			}
			db := assetDB(t, append(steps, allow, none)...)
			if tc.name == "removal error" {
				failAssetCommand(db, "find", "activityResources", 4)
			}
			got, key, code := assetWork(db.DB).MemberAction(t.Context(), user, assetAction("leave"))
			if code != tc.want || code == 200 && (got == nil || key != "asset.requests.changed" || got.Status != "deleted" || got.AcceptedMemberDelta+got.PendingMemberDelta != -1 || (got.PendingMemberDelta == -1) != (tc.name == "pending")) {
				t.Fatal(got, key, code, len(db.Commands))
			}
		})
	}
	previous := bson.M{"booking": bson.M{"totalAmount": 10.0, "currency": "EUR"}}
	row := changeAssignmentAmount(other, previous)
	changed := replacementRequest(row, dto.AssetMemberStatusChangeRequest{PaymentSessionID: " next "})["booking"].(bson.M)
	if changed["totalAmount"] != 10.0 || changed["currency"] != "EUR" || changed["paymentSessionId"] != "next" || changed["previousTotalAmount"] != nil || other["booking"].(bson.M)["currency"] != nil {
		t.Fatal(changed, other)
	}
}

func TestAssignmentTakeoverGuards(t *testing.T) {
	for _, name := range []string{"pending", "from missing", "from actor", "policies", "already", "someone else", "missing previous", "invalid payment", "pending payment"} {
		t.Run(name, func(t *testing.T) {
			q := assetAction("take-over")
			actor := borrowRequest("u", "accepted")
			past := borrowRequest("past", "D")
			past["id"] = "old"
			asset := assetWithRequests(actor, past)
			manager := "past"
			want := 200
			switch name {
			case "pending":
				actor["status"] = "pending"
			case "from missing":
				q.PreviousManagerUserID = ""
			case "from actor":
				q.PreviousManagerUserID = "u"
			case "policies":
				asset["policiesEnabled"] = true
				asset["policies"] = bson.A{bson.M{"id": "consent"}}
			case "already":
				manager = "u"
			case "someone else":
				manager = "other"
			case "missing previous":
				past["booking"].(bson.M)["eventId"] = "other"
				asset = assetWithRequests(actor, bson.M{"requestKind": "manual", "status": "D"}, borrowRequest("other", "D"), past)
			case "invalid payment":
				q.PaymentSessionID = "unexpected"
				want = 409
			case "pending payment":
				asset["pendingAssignmentPayment"] = bson.M{}
				want = 409
			}
			db := assetDB(t, assetRows(asset), assignmentManagerRows(manager))
			got, key, code := assetWork(db.DB).MemberAction(t.Context(), bson.M{"userId": "u"}, q)
			if code != want || key != "" || (got != nil) != (name == "already") {
				t.Fatal(got, key, code)
			}
		})
	}
}

func TestAssignmentTakeover(t *testing.T) {
	for _, tc := range []struct {
		name        string
		paid, retry bool
		code        int
		success     bool
	}{
		{"transfer error", false, false, 503, false}, {"lost free", false, false, 200, false},
		{"conflict", false, false, 409, false}, {"rollback error", false, false, 503, false}, {"projection", false, false, 503, false},
		{"free", false, false, 200, true}, {"totals error", false, false, 503, false}, {"totals", false, false, 200, true},
		{"intent error", true, false, 503, false}, {"mismatched intent", true, true, 409, false},
		{"lost", true, false, 200, false}, {"lookup error", true, false, 503, false}, {"cleanup error", true, false, 503, false},
		{"another worker", true, false, 200, false}, {"lost retry", true, true, 200, false}, {"apply error", true, false, 503, false},
		{"payment error", true, false, 503, false}, {"clear error", true, false, 503, false}, {"clear conflict", true, false, 409, false},
		{"retry", true, true, 200, true}, {"paid", true, false, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := assetAction("take-over")
			actor, past := borrowRequest("u", "accepted"), borrowRequest("past", "D")
			past["id"] = "former"
			a := assetWithRequests(actor, past)
			a["version"] = int64(1)
			manager := "past"
			if tc.paid {
				q.PaymentSessionID = "new-session"
				past["booking"].(bson.M)["paymentSessionId"] = "old-session"
				// Retrying a booked payment only needs to finish linking the pair.
				if tc.name != "apply error" {
					actor["booking"].(bson.M)["paymentSessionId"] = q.PaymentSessionID
				}
			}
			if tc.retry {
				a["pendingAssignmentPayment"] = bson.M{"eventId": "e", "subEventId": "s", "requestId": "r", "predecessor": "old", "successor": "new"}
				if tc.name == "mismatched intent" {
					a["pendingAssignmentPayment"] = bson.M{"requestId": "different"}
				}
				if tc.name == "retry" {
					manager = "u"
				}
			}
			old := bson.M{"_id": "old", "userId": "past", "sourceId": "a", "successorPaymentId": "new", "refundStatus": "full"}
			next := bson.M{"_id": "new", "userId": "u", "sourceId": "a", "status": "approved", "predecessorPaymentId": "old"}
			db := assetDB(t, assetRows(a), assignmentManagerRows(manager))
			respond := db.Respond
			writes, transfers, profiles := 0, 0, 0
			db.Respond = func(cmd string, body bson.M) bson.D {
				if len(db.Commands) <= 2 {
					return respond(cmd, body)
				}
				switch {
				case cmd == "find" && body[cmd] == "payments":
					filter := body["filter"].(bson.M)
					if filter["_id"] != nil && tc.name == "payment error" {
						return testdb.Failure()
					}
					if filter["gatewaySessionId"] == "old-session" || filter["_id"] == "old" {
						return assetRows(old)
					}
					return assetRows(next)
				case cmd == "find" && body[cmd] == "users":
					profiles++
					if profiles == 2 && tc.name == "apply error" {
						return testdb.Failure()
					}
					if fields, ok := body["projection"].(bson.M); ok && fields["paymentSpentTotals"] != nil {
						if tc.name == "totals error" {
							return testdb.Failure()
						}
						if tc.name == "totals" {
							return assetRows(bson.M{"paymentSpentTotals": bson.M{"EUR": 3}})
						}
					}
				case cmd == "update" && body[cmd] == "assets":
					writes++
					if writes == 1 {
						switch tc.name {
						case "intent error":
							return testdb.Failure()
						case "conflict", "rollback error":
							return testdb.Written(0)
						}
					}
					if writes == 2 && tc.name == "cleanup error" {
						return testdb.Failure()
					}
					if writes == 3 {
						if tc.name == "clear error" {
							return testdb.Failure()
						}
						if tc.name == "clear conflict" {
							return testdb.Written(0)
						}
					}
				case cmd == "update" && body[cmd] == "activityResources":
					transfers++
					switch tc.name {
					case "lost free", "lost", "lookup error", "cleanup error", "another worker", "lost retry":
						return testdb.Written(0)
					case "transfer error":
						return testdb.Failure()
					case "rollback error":
						if transfers > 1 {
							return testdb.Failure()
						}
					}
				case cmd == "find" && body[cmd] == "activityResources":
					if tc.name == "lookup error" {
						return testdb.Failure()
					}
					if tc.name == "another worker" {
						return assignmentManagerRows("u")
					}
				case cmd == "find" && body[cmd] == "assetRequests" && tc.name == "projection":
					return testdb.Failure()
				}
				return respond(cmd, body)
			}
			got, key, code := assetWork(db.DB).MemberAction(t.Context(), bson.M{"userId": "u"}, q)
			if code != tc.code || (got != nil) != tc.success || tc.success && (key != "asset.assignment.taken-over" || got.Status != "accepted") {
				t.Fatal(code, got, key, writes, transfers, profiles)
			}
			if tc.name == "totals" && (got.PaymentTotals["outgoing"].(bson.M)["EUR"] != int32(3) || got.PaymentTotals["all"] == nil) {
				t.Fatal(got)
			}
			if tc.name == "conflict" && transfers != 2 || tc.name == "retry" && transfers != 0 || tc.name == "paid" && writes != 3 || tc.name == "another worker" && writes != 1 || tc.name == "lost" && tc.paid && writes != 2 {
				t.Fatal(writes, transfers)
			}
		})
	}
}
