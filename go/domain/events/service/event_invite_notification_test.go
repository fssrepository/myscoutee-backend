package service

import (
	"slices"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestInviteAudienceAndRequests(t *testing.T) {
	ctx := t.Context()
	e := bson.M{"sourceId": "e", "location": "Budapest", "startAtIso": "1970-01-01T00:00:01Z"}
	d := new(eventDelivery)
	for _, tc := range []struct {
		event bson.M
		actor string
		ids   []string
	}{
		{nil, "a", []string{"u"}}, {e, "", []string{"u"}}, {e, "a", []string{"a"}},
	} {
		if err := writeEventRequests(ctx, nil, tc.event, tc.ids, tc.actor, "now"); err != nil {
			t.Fatal(err)
		}
	}
	if err := NotifyInvitees(ctx, d, nil, []string{"u"}, "a"); err != nil {
		t.Fatal(err)
	}
	if err := NotifyInvitees(ctx, d, e, []string{"a"}, "a"); err != nil || len(d.intents) != 0 {
		t.Fatal(err, d.intents)
	}
	a := EventAction{Actor: "a", Before: bson.M{"invitedMemberUserIds": []string{"u", "v", "a"}, "pendingMemberUserIds": []string{"u", "a", "p"}}}
	db := testdb.Offline(t, testdb.Written(1))
	if err := a.NotifyPendingInvitees(ctx, db.DB, d, e); err != nil || len(d.intents) != 1 {
		t.Fatal(err, d.intents)
	}
	intent := d.intents[0]
	if !slices.Equal(intent.RecipientUserIDs, []string{"u"}) || intent.Payload["timestampMillis"] != "1000" || intent.Body != "Invitation · Budapest" {
		t.Fatal(intent)
	}
	e["createdDate"] = "1970-01-01T00:00:00Z"
	if err := NotifyInvitees(ctx, d, e, []string{"u"}, "a"); err != nil || d.intents[1].Payload["timestampMillis"] != "" {
		t.Fatal(err, d.intents)
	}
}

func TestJoinNotifications(t *testing.T) {
	ctx := t.Context()
	u, e := bson.M{"userId": "u"}, bson.M{"sourceId": "e"}
	if err := notifyJoinRequestChanged(ctx, nil, e, u, []string{"u"}, "now", false); err != nil {
		t.Fatal(err)
	}
	for _, cancelled := range []bool{false, true} {
		d := new(eventDelivery)
		if err := notifyJoinRequestChanged(ctx, d, e, u, []string{"a", "a", "u"}, "now", cancelled); err != nil {
			t.Fatal(err)
		}
		n := d.intents[0]
		if !slices.Equal(n.RecipientUserIDs, []string{"a"}) || (n.Payload["cancelledAtIso"] == "now") != cancelled || (n.Payload["requestedAtIso"] == "now") == cancelled {
			t.Fatal(n)
		}
	}
	a := &EventApproval{Event: e, At: "then"}
	if err := NotifyJoined(ctx, nil, a, "u"); err != nil {
		t.Fatal(err)
	}
	d := new(eventDelivery)
	if err := NotifyApproved(ctx, d, a, "u", "a"); err != nil || d.intents[0].Payload["approvedAtIso"] != "then" {
		t.Fatal(err, d.intents)
	}
	a.Recipients = []string{"a"}
	for _, invite := range []bool{true, false} {
		a.Invitation = invite
		if err := NotifyJoined(ctx, d, a, "u"); err != nil {
			t.Fatal(err)
		}
		n := d.intents[len(d.intents)-1]
		if (n.Type == "event-invitation-accepted") != invite || (n.Payload["joinOccurrenceId"] != "") == invite {
			t.Fatal(n)
		}
	}
}

func TestEventMemberStatusRecipients(t *testing.T) {
	ctx := t.Context()
	change := &EventMemberStatus{Event: bson.M{"sourceId": "e"}, At: "now", Action: "removed"}
	if err := NotifyEventMemberStatus(ctx, nil, change, "u", "u"); err != nil {
		t.Fatal(err)
	}
	if err := NotifyEventMemberStatus(ctx, &eventDelivery{fail: true}, change, "u", "actor"); err == nil {
		t.Fatal("target")
	}
	change.Accepted = []string{"actor", "u", "member"}
	for _, action := range []string{"left", "removed", "reinstated", "blocked"} {
		change.Action = action
		d := new(eventDelivery)
		if err := NotifyEventMemberStatus(ctx, d, change, "u", "actor"); err != nil || len(d.intents) != 2 {
			t.Fatal(err, d.intents)
		}
		a, b := d.intents[0], d.intents[1]
		if !slices.Equal(a.RecipientUserIDs, []string{"u"}) || !slices.Equal(b.RecipientUserIDs, []string{"member"}) || (a.Tag != b.Tag) != (action == "left" || action == "removed") || (a.Payload["notification_tone"] == "success") != (action == "reinstated") {
			t.Fatal(a, b)
		}
	}
}

func TestStageAndTicketNotices(t *testing.T) {
	ctx := t.Context()
	stage := bson.M{"id": "s", "tournamentLeaderboardType": "score", "stageStatus": "RS"}
	stages := bson.A{stage}
	d := new(eventDelivery)
	for _, e := range []bson.M{nil, {"status": "D"}, {"subEvents": bson.A{bson.M{"tournamentLeaderboardType": "score"}}}, {"subEvents": stages}, {"subEvents": stages, "creatorUserId": "c"}} {
		if err := NotifyTournamentStartReview(ctx, d, e, nil, "a"); err != nil || len(d.intents) != 0 {
			t.Fatal(err, d.intents)
		}
	}
	e := bson.M{"sourceId": "e", "creatorUserId": "c", "subEvents": stages}
	if err := NotifyTournamentStartReview(ctx, d, e, bson.M{"admins": []string{"a", "c"}}, "a"); err != nil || !slices.Equal(d.intents[0].RecipientUserIDs, []string{"a", "c"}) {
		t.Fatal(err, d.intents)
	}
	n := stageNotice(e, "s", "a", "u", "kind", "scope", nil, "", "", map[string]string{"": "bad", "empty": "", "stageResultRevision": "3"})
	if n.Tag != "kind-e-r3" || n.Payload[""] != "" {
		t.Fatal(n)
	}
	if _, ok := n.Payload["empty"]; ok {
		t.Fatal(n.Payload)
	}
	sync := EventSync{Event: e, ID: "e"}
	for _, old := range []bson.M{nil, {"ticketing": true}, {}} {
		sync.Before = old
		if err := sync.NotifyTicketing(ctx, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	e["ticketing"] = true
	if err := sync.NotifyTicketing(ctx, d, nil); err != nil || len(d.intents) != 1 {
		t.Fatal(err, d.intents)
	}
	if err := sync.NotifyTicketing(ctx, d, bson.M{"acceptedMemberUserIds": []string{"c", "u"}}); err != nil || !slices.Equal(d.intents[1].RecipientUserIDs, []string{"u"}) {
		t.Fatal(err, d.intents)
	}
}
