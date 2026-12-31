package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	notify "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/api"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type feedbackOutbox struct {
	notify.NotificationDelivery
	intents []notify.NotificationIntent
	fail    bool
}

func (o *feedbackOutbox) Enqueue(_ context.Context, i notify.NotificationIntent) (*notify.Receipt, error) {
	if o.fail {
		return nil, errors.New("failed delivery")
	}
	o.intents = append(o.intents, i)
	return &notify.Receipt{}, nil
}

func submission(t *testing.T) FeedbackSubmission {
	t.Helper()
	var q FeedbackSubmission
	if err := json.Unmarshal([]byte(`{"userId":"me","feedback":{"eventId":"e","cards":[{"id":"feedback-event-e","kind":"event","targetUserId":"host","answerPrimary":"good","eventComment":"  good event  "}]}}`), &q); err != nil {
		t.Fatal(err)
	}
	return q
}
func TestSubmitValidation(t *testing.T) {
	me := bson.M{"userId": "me"}
	for _, change := range []func(*FeedbackSubmission){
		func(q *FeedbackSubmission) { q.Feedback.Cards = nil },
		func(q *FeedbackSubmission) { q.Feedback.Cards[0].ID = "unknown" },
		func(q *FeedbackSubmission) { q.Feedback.Cards[0].Kind = "attendee" },
		func(q *FeedbackSubmission) { q.Feedback.Cards[0].TargetID = "other" },
		func(q *FeedbackSubmission) { q.Feedback.Cards[0].Comment = strings.Repeat("ő", 161) },
	} {
		q := submission(t)
		change(&q)
		db := testdb.Offline(t, feedbackAccess(detailSteps()[:2]...)...)
		if _, code := Submit(t.Context(), db.DB, me, q, nil); code != 400 || len(db.Commands) != 6 {
			t.Fatal(code, len(db.Commands))
		}
	}
	q := submission(t)
	if _, code := Submit(t.Context(), nil, me, FeedbackSubmission{}, nil); code != 400 {
		t.Fatal(code)
	}
	if _, code := Submit(t.Context(), nil, nil, q, nil); code != 400 {
		t.Fatal(code)
	}
	q.UserID = "other"
	if _, code := Submit(t.Context(), nil, me, q, nil); code != 403 {
		t.Fatal(code)
	}
	q.UserID = ""
	steps := feedbackAccess()
	steps[0] = testdb.Rows("activityMembers")
	if _, code := Submit(t.Context(), testdb.Offline(t, steps...).DB, me, q, nil); code != 403 {
		t.Fatal(code)
	}
	if _, code := Submit(t.Context(), testdb.Offline(t, feedbackAccess(testdb.Rows("events"))...).DB, me, q, nil); code != 404 {
		t.Fatal(code)
	}
}

func TestSubmitFeedback(t *testing.T) {
	me := bson.M{"userId": "me"}
	q := submission(t)
	w := testdb.Written(1)
	steps := feedbackAccess(detailSteps()[:2]...)
	steps = append(steps, testdb.Rows(states), w, w, w, w, w, testdb.Rows("events"), testdb.Rows("feedbackAnswers"), w,
		testdb.Rows("users", bson.M{"userId": "host"}), testdb.Rows("affinityConfigs"), testdb.Rows("affinityRecomputeTasks", bson.M{"pendingCounterTracked": true}), w)
	steps = append(steps, detailSteps()...)
	for _, i := range []int{0, 4, 5, 6, 7, 8, 12, 15, 16, 19, -1} {
		replies := slices.Clone(steps)
		if i >= 0 {
			replies[i] = testdb.Failure()
		}
		db := testdb.Offline(t, replies...)
		out := &feedbackOutbox{}
		row, code := Submit(t.Context(), db.DB, me, q, out)
		if i >= 0 {
			if code != 503 || len(db.Commands) != i+1 {
				t.Fatal(i, code, len(db.Commands))
			}
		} else {
			if code != 200 || row["eventId"] != "e" || len(out.intents) != 1 || !slices.Equal(out.intents[0].RecipientUserIDs, []string{"host"}) {
				t.Fatal(code, row, out.intents, len(db.Commands))
			}
			if cmd := db.Commands[7]; cmd.Lookup("updates", "0", "u", "$set", "eventComment").StringValue() != "good event" || !cmd.Lookup("updates", "0", "upsert").Boolean() {
				t.Fatal(cmd)
			}
		}
	}
	if _, code := Submit(t.Context(), testdb.Offline(t, steps...).DB, me, q, &feedbackOutbox{fail: true}); code != 503 {
		t.Fatal(code)
	}
	for _, fallback := range []bool{false, true} {
		replies := slices.Clone(steps)
		req := submission(t)
		if fallback {
			replies[5] = testdb.Rows("users")
			req.Feedback.Cards[0].TargetID = "me"
		} else {
			event := endedEvent()
			event["acceptedMemberUserIds"] = bson.A{"me", "host", "peer"}
			replies[4] = testdb.Rows("events", event)
			replies[5] = testdb.Rows("users", bson.M{"userId": "peer"}, bson.M{"userId": "host"})
			card := &req.Feedback.Cards[0]
			card.ID, card.Kind, card.TargetID = "feedback-attendee-e-peer", "attendee", "peer"
			replies[6] = testdb.Rows(states, bson.M{"_id": "s", "submittedAtIso": "old"})
			replies = slices.Delete(replies, 9, 12)
		}
		db := testdb.Offline(t, replies...)
		out := &feedbackOutbox{}
		if _, code := Submit(t.Context(), db.DB, me, req, out); code != 200 || len(out.intents) != 0 || len(db.Commands) != len(replies) {
			t.Fatal(code, len(db.Commands), out.intents)
		}
	}
}

func TestNoFeedbackTargets(t *testing.T) {
	if err := refreshFeedbackTargets(t.Context(), nil, nil); err != nil {
		t.Fatal(err)
	}
}
