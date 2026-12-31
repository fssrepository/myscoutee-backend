package service

import (
	"errors"
	"strings"
	"testing"

	groups "github.com/fssrepository/myscoutee-backend/go/domain/groups/api"
	media "github.com/fssrepository/myscoutee-backend/go/domain/media/api"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const voteEnd = "2099-01-01T00:00:00.000Z"

func communityVote() bson.M {
	return bson.M{"_id": "v", "communityId": "g", "status": "published", "voting": true, "deadlineIso": voteEnd, "version": int64(1)}
}
func votingMembers() bson.D {
	return communityRows(bson.M{"userId": "owner", "role": "Admin"}, bson.M{"userId": "member", "votingEligible": true})
}
func votingUser() bson.D {
	return communityRows(bson.M{"userId": "p", "menuCounters": bson.M{"votes": 2, "announcement_published_votes": 3, "announcement_published_notices": 1}})
}

func TestViewAnnouncements(t *testing.T) {
	fail, none, group, members := testdb.Failure(), communityRows(), communityGroup(), votingMembers()
	row := communityVote()
	row["ballots"] = bson.A{bson.M{"voterAccountId": "member", "choice": "yes"}, bson.M{"voterAccountId": "member", "choice": "no"}, bson.M{"voterAccountId": "left", "choice": "yes"}}
	draft := communityRows(bson.M{"communityId": "g", "status": "draft"})
	for _, tc := range []struct {
		actor  string
		steps  []bson.D
		status int
	}{
		{"member", []bson.D{fail}, 503}, {"member", []bson.D{none}, 404}, {"member", []bson.D{draft, fail}, 503}, {"member", []bson.D{draft, none}, 404},
		{"other", []bson.D{draft, group, members}, 404}, {"member", []bson.D{draft, group, members}, 404},
		{"owner", []bson.D{draft, group, members, fail}, 503}, {"owner", []bson.D{draft, group, members, none}, 200},
		{"member", []bson.D{communityRows(row), group, members, votingUser()}, 200},
	} {
		got, s := AnnouncementDetail(t.Context(), testdb.Offline(t, tc.steps...).DB, tc.actor, "v")
		if s != tc.status {
			t.Fatal(tc, s)
		}
		if s == 200 && tc.actor == "member" && (got["eligibleMembers"] != 2 || got["canVote"] != true || got["myBallot"] != "yes" || got["votesCount"] != 2 || got["results"].(map[string]int)["yes"] != 2) {
			t.Fatal(got)
		}
	}
	for _, tc := range []struct {
		status, cursor, filter string
		steps                  []bson.D
		want, total            int
		next                   any
	}{
		{"", "", "", []bson.D{fail}, 503, 0, nil}, {"bad", "", "", nil, 400, 0, nil}, {"trash", "", "", nil, 403, 0, nil},
		{"published", "bad", "", nil, 400, 0, nil}, {"", "", "", []bson.D{group, members, fail}, 503, 0, nil},
		{"", "", "", []bson.D{group, members, none, fail}, 503, 0, nil},
		{"", "1", " YES ", nil, 200, 3, "2"}, {"published", "", "off", nil, 200, 1, nil}, {"", "", "", nil, 200, 4, "1"},
	} {
		filter, ok := VotingFilter(tc.filter)
		if !ok {
			t.Fatal(tc)
		}
		steps := tc.steps
		if steps == nil {
			steps = []bson.D{group, members, communityRows(row), votingUser()}
		}
		db := testdb.Offline(t, steps...)
		got, s := AnnouncementsPage(t.Context(), db.DB, "member", AnnouncementQuery{Group: "g", Size: 1, Status: tc.status, Cursor: tc.cursor, Voting: filter})
		if s != tc.want || s == 200 && (got["total"] != tc.total || got["nextCursor"] != tc.next) {
			t.Fatal(tc, got, s)
		}
	}
	if _, ok := VotingFilter("maybe"); ok {
		t.Fatal("invalid voting filter")
	}
	if _, s := announcementAudience(t.Context(), testdb.Offline(t, group, members).DB, "owner", groups.BaseIDs[1], true); s != 200 {
		t.Fatal(s)
	}
	if _, s := announcementAudience(t.Context(), testdb.Offline(t, communityRows(bson.M{"policy": bson.M{"memberMatching": true}}), members).DB, "owner", "matching", true); s != 404 {
		t.Fatal(s)
	}
	if _, s := announcementAudience(t.Context(), nil, "owner", groups.BaseIDs[0], true); s != 404 {
		t.Fatal(s)
	}
	for _, tc := range []struct {
		deadline string
		closed   any
		want     bool
	}{{"", nil, false}, {taskStart, nil, true}, {voteEnd, nil, false}, {voteEnd, taskStart, true}} {
		v := announcementView{}
		if got := v.item(bson.M{"voting": true, "deadlineIso": tc.deadline, "closedAtIso": tc.closed}); got["closed"] != tc.want {
			t.Fatal(got)
		}
	}
}

func TestSaveAnnouncement(t *testing.T) {
	bad := bson.M{"bad": make(chan int)}
	if _, err := announcementAttachments(bad); err == nil {
		t.Fatal("invalid previous data")
	}
	if err := insertAnnouncement(t.Context(), nil, bad, audience{}); err == nil {
		t.Fatal("invalid draft")
	}
	none, fail := communityRows(), testdb.Failure()
	file := media.DocumentAttachment{Name: "doc", URL: "original", MimeType: new("application/pdf"), SizeBytes: 24}
	for _, tc := range []struct {
		name string
		want int
	}{
		{"denied", 403}, {"title", 400}, {"long", 400}, {"nil", 400}, {"body", 400}, {"count", 400}, {"bad file", 400}, {"deadline", 400},
		{"insert", 503}, {"counters", 503}, {"draft", 200}, {"vote", 200},
		{"missing", 404}, {"wrong", 400}, {"trash", 400}, {"version", 409}, {"ballots", 409}, {"broken", 503}, {"conflict", 409},
		{"update failure", 503}, {"sync failure", 503}, {"retained", 200}, {"remove", 200}, {"old deadline", 200}, {"same deadline", 200}, {"reopen", 200}, {"notify", 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := SaveAnnouncementRequest{CommunityID: "g", Title: " News ", Body: new(" story ")}
			actor := "owner"
			steps := []bson.D{communityGroup(), votingMembers()}
			box := &communityOutbox{}
			switch tc.name {
			case "denied":
				actor = "member"
			case "title":
				q.Title = ""
			case "long":
				q.Title = strings.Repeat("x", 161)
			case "nil":
				q.Body = nil
			case "body":
				q.Body = new(strings.Repeat("x", 12001))
			case "count":
				q.Attachments = make([]media.DocumentAttachment, 11)
			case "bad file":
				q.Attachments = []media.DocumentAttachment{{}}
			case "deadline":
				q.Voting = true
			case "insert":
				steps = append(steps, fail)
			case "counters":
				steps = append(steps, testdb.Written(1), fail)
			case "vote", "draft":
				q.Voting = tc.name == "vote"
				q.DeadlineISO = voteEnd
				steps = append(steps, testdb.Written(1), none, communityValue(bson.M{"_id": "v"}), none)
			default:
				old := communityVote()
				q.ID, q.Version = new("v"), new(int64(1))
				switch tc.name {
				case "wrong":
					old["communityId"] = "other"
				case "trash":
					old["status"] = "trash"
				case "version":
					q.Version = nil
				case "ballots":
					old["ballots"] = bson.A{bson.M{"choice": "yes"}}
				case "broken":
					old["attachments"] = 1
				case "retained", "remove":
					old["attachments"] = []media.DocumentAttachment{file}
					if tc.name == "retained" {
						q.Attachments = []media.DocumentAttachment{file}
					}
				case "old deadline", "same deadline", "reopen":
					q.Voting = true
					q.DeadlineISO = voteEnd
					if tc.name == "old deadline" {
						q.DeadlineISO = taskStart
					}
					if tc.name == "reopen" {
						old["deadlineIso"] = taskStart
					}
				case "notify":
					box.err = errors.New("enqueue")
				}
				steps = append(steps, communityRows(old), communityGroup(), votingMembers())
				result := communityVote()
				result["version"] = int64(2)
				steps = append(steps, communityValue(result), none, communityValue(result), votingUser(), none)
				switch tc.name {
				case "missing":
					steps[2] = none
				case "conflict":
					steps[5] = communityValue(nil)
				case "update failure":
					steps[5] = fail
				case "sync failure":
					steps[6] = fail
				}
			}
			db := testdb.Offline(t, steps...)
			got, s := SaveAnnouncement(t.Context(), db.DB, actor, "profile", q, box)
			if s != tc.want {
				t.Fatal(s, got, len(db.Commands))
			}
			if s != 200 {
				return
			}
			if q.ID == nil {
				if got["title"] != "News" || got["body"] != "story" || got["status"] != "draft" || len(box.keys) != 0 {
					t.Fatal(got, box)
				}
			} else {
				want := "announcement-updated:v:2"
				update := db.Commands[5].Lookup("update").Document()
				if tc.name == "reopen" {
					want = "announcement-reopened:v:2"
					if update.Lookup("$set", "closureNotifiedAtIso").Type != bson.TypeNull {
						t.Fatal(update)
					}
				}
				if len(box.keys) != 1 || box.keys[0] != want || (update.Lookup("$addToSet").Type != 0) != (tc.name == "remove") {
					t.Fatal(box, update)
				}
			}
		})
	}
}

func TestAnnouncementActions(t *testing.T) {
	fail, none, profile := testdb.Failure(), communityRows(), votingUser()
	for _, tc := range []struct {
		name, action string
		want         int
	}{
		{"missing", "vote", 404}, {"draft", "vote", 409}, {"notice", "vote", 409}, {"closed", "vote", 409}, {"bad choice", "vote", 409},
		{"duplicate", "vote", 409}, {"ineligible", "vote", 403}, {"conflict", "vote", 409}, {"notify", "vote", 503}, {"vote", "vote", 200},
		{"denied", "publish", 403}, {"notice", "close", 400}, {"draft", "close", 400}, {"conflict", "close", 409},
		{"notify", "close", 503}, {"mark", "close", 503}, {"closed", "close", 200}, {"sent", "close", 200}, {"close", "close", 200},
		{"invalid", "bad", 400}, {"conflict", "publish", 409}, {"publish", "publish", 200}, {"republish", "publish", 200},
		{"notify", "publish", 503}, {"trash", "trash", 200}, {"restore", "restore", 200}, {"unpublish", "unpublish", 200},
	} {
		t.Run(tc.action+"/"+tc.name, func(t *testing.T) {
			row := communityVote()
			actor := "owner"
			if tc.action == "vote" && tc.name != "draft" || tc.name == "denied" {
				actor = "member"
			}
			cmd := AnnouncementCommand{Action: tc.action, Choice: "yes"}
			switch tc.name {
			case "draft", "publish":
				row["status"] = "draft"
			case "restore":
				row["status"] = "trash"
			case "notice":
				row["voting"] = false
			case "closed", "mark":
				row["closedAtIso"] = taskStart
			case "sent":
				row["closedAtIso"] = taskStart
				row["closureNotifiedAtIso"] = taskStart
			case "bad choice":
				cmd.Choice = "other"
			case "duplicate":
				row["ballots"] = bson.A{bson.M{"voterAccountId": "member"}}
			case "ineligible":
				actor = "owner"
			case "vote":
				row["ballots"] = bson.A{bson.M{"voterAccountId": "other"}}
			case "republish":
				row["publishedAtIso"] = taskStart
			}
			steps := []bson.D{communityRows(row), communityGroup(), votingMembers()}
			updated := communityVote()
			if tc.action == "close" {
				updated["closedAtIso"] = taskStart
			}
			if row["closedAtIso"] == nil {
				steps = append(steps, communityValue(updated), none, communityValue(updated))
			}
			steps = append(steps, profile)
			if tc.action == "close" {
				steps = append(steps, testdb.Written(1))
			}
			steps = append(steps, none)
			switch tc.name {
			case "missing":
				steps[0] = none
			case "conflict":
				steps[3] = communityValue(nil)
			case "notify":
				steps[6] = fail
			case "mark":
				steps[4] = fail
			}
			db := testdb.Offline(t, steps...)
			box := &communityOutbox{}
			got, status := AnnouncementAction(t.Context(), db.DB, actor, "v", cmd, box)
			if status != tc.want {
				t.Fatal(got, status, len(db.Commands))
			}
			if status == 200 {
				if tc.name == "vote" {
					query := db.Commands[3].Lookup("query").Document()
					if query.Lookup("ballots.voterAccountId", "$ne").StringValue() != actor || query.Lookup("deadlineIso", "$gt").StringValue() == "" || len(box.keys) != 1 || box.keys[0] != "announcement-voted:v:member" {
						t.Fatal(query, box)
					}
				}
				if tc.name == "publish" || tc.name == "republish" {
					if (db.Commands[3].Lookup("update", "$set", "publishedAtIso").Type != 0) != (tc.name == "publish") {
						t.Fatal(db.Commands[3])
					}
				}
			}
		})
	}
}

func TestAnnouncementAdminScope(t *testing.T) {
	db := testdb.Offline(t, communityGroup(), votingMembers(), communityRows(), communityRows(), communityRows())
	got, status := AnnouncementsPage(t.Context(), db.DB, "owner", AnnouncementQuery{Group: "g", Status: "draft"})
	if status != 200 || got["total"] != 0 {
		t.Fatal(got, status)
	}
	roster := audience{id: "g", accepted: []bson.M{{"userId": "owner", "role": "Admin"}, {"userId": "other"}}}
	box := &communityOutbox{}
	if err := notifyAnnouncement(t.Context(), db.DB, box, roster, communityVote(), "member", "voted", "member", true); err != nil || len(box.keys) != 0 {
		t.Fatal(err, box)
	}
	ids, _ := db.Commands[4].Lookup("filter", "accountUserId", "$in").Array().Values()
	if len(ids) != 1 || ids[0].StringValue() != "owner" {
		t.Fatal(ids)
	}
}

func TestAnnouncementDirectory(t *testing.T) {
	db := testdb.Offline(t, communityRows(communityVote()), communityRows(), testdb.Failure())
	row, err := Announcement(t.Context(), db.DB, "v")
	if err != nil || row == nil || (*row)["communityId"] != "g" || db.Commands[0].Lookup("filter", "_id").StringValue() != "v" || db.Commands[0].Lookup("projection", "status").AsInt64() != 1 {
		t.Fatal(row, err)
	}
	if row, err := Announcement(t.Context(), db.DB, "missing"); row != nil || err != nil {
		t.Fatal(row, err)
	}
	if _, err := Announcement(t.Context(), db.DB, "v"); err == nil {
		t.Fatal("lookup failure lost")
	}
}
