package service

import (
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func inviteResult(row bson.M) bson.D {
	return bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: row}}
}

func TestInviteIndexes(t *testing.T) {
	w, f := testdb.Written(1), testdb.Failure()
	for _, steps := range [][]bson.D{{f}, {w, f}, {w, w, w}} {
		db := testdb.Offline(t, steps...)
		if err := EnsureInviteIndexes(t.Context(), db.DB); (err == nil) != (len(steps) == 3) || len(db.Commands) != len(steps) {
			t.Fatal(err, len(db.Commands))
		}
		for i, cmd := range db.Commands {
			key := []string{"tokenHash", "externalId", "internalId"}[i]
			if !cmd.Lookup("indexes", "0", "unique").Boolean() || cmd.Lookup("indexes", "0", "key", key).AsInt64() != 1 {
				t.Fatal(cmd)
			}
		}
	}
}

func inviteEndpoint() bson.D {
	return testdb.Rows("deploymentConfigurations", bson.M{"integration": bson.M{"publicBaseUrl": "https://example.org/api"}})
}
func inviteAffiliate() bson.D { return inviteResult(bson.M{"code": "ref"}) }
func inviteAdmin() []bson.D {
	return []bson.D{testdb.Rows("communityGroups", bson.M{"_id": "g"}), testdb.Rows("activityMembers", bson.M{"role": "Admin", "status": "accepted"})}
}

func invitePermission() []bson.D {
	return []bson.D{testdb.Rows("activityMembers"), testdb.Rows("events", bson.M{"creatorUserId": "owner"}), testdb.Rows("accessPolicyDefinitions", bson.M{"permission": "invite", "resourceType": "event", "required": bson.A{"actorCanManageEvent"}}), testdb.Rows("accessGrants")}
}

func TestInvitationURL(t *testing.T) {
	affiliate, endpoint, fail := inviteAffiliate(), inviteEndpoint(), testdb.Failure()
	workspace := testdb.Rows("users", bson.M{"workspaceGroupId": "g"})
	for _, tc := range []struct {
		kind, mode string
		replies    []bson.D
	}{
		{"event", "", []bson.D{fail}},
		{"event", "", []bson.D{affiliate, fail}},
		{"event", "", []bson.D{affiliate, endpoint, fail}},
		{"event", "dating", []bson.D{affiliate, endpoint, testdb.Rows("users")}},
		{"event", "work", []bson.D{affiliate, endpoint, workspace, testdb.Rows("communityGroups", bson.M{"groupType": "work"})}},
		{"community", "", []bson.D{affiliate, endpoint, fail}},
		{"community", "community", []bson.D{affiliate, endpoint, testdb.Rows("communityGroups", bson.M{"groupType": "community"})}},
		{"community", "dating", []bson.D{affiliate, endpoint, testdb.Rows("communityGroups")}},
	} {
		db := testdb.Offline(t, tc.replies...)
		url, mode, err := invitationURL(t.Context(), db.DB, "owner", tc.kind, "g")
		if (err != nil) != (tc.mode == "") || mode != tc.mode || err == nil && url != "https://example.org/game?affiliate=ref" || len(db.Commands) != len(tc.replies) {
			t.Fatal(tc.kind, url, mode, err)
		}
	}
}

func TestParticipantInviteValidation(t *testing.T) {
	u := bson.M{"userId": "owner"}
	fail, owned := testdb.Failure(), testdb.Rows("events", bson.M{"_id": "event"})
	for _, tc := range []struct {
		profile bson.M
		kind    string
		steps   []bson.D
		want    int
	}{
		{nil, "community", nil, 401}, {u, "community", []bson.D{testdb.Rows("communityGroups")}, 404},
		{u, "event", []bson.D{testdb.Rows("events")}, 404}, {u, "event", []bson.D{fail}, 503},
		{u, "event", []bson.D{owned, fail}, 503}, {u, "event", []bson.D{owned, testdb.Rows("activityMembers"), owned, testdb.Rows("accessPolicyDefinitions")}, 403},
		{u, "event", append([]bson.D{owned}, invitePermission()...), 400},
	} {
		db := testdb.Offline(t, tc.steps...)
		if _, status := CreateParticipantInvites(t.Context(), db.DB, tc.profile, "owner", tc.kind, "g", nil); status != tc.want || len(db.Commands) != len(tc.steps) {
			t.Fatal(tc.kind, status, len(db.Commands))
		}
	}
	for _, ids := range [][]string{make([]string, 1001), {" "}, {"id", " id "}, {strings.Repeat("😀", 101)}} {
		db := testdb.Offline(t, inviteAdmin()...)
		if _, status := CreateParticipantInvites(t.Context(), db.DB, u, "owner", "community", "g", ids); status != 400 || len(db.Commands) != 2 {
			t.Fatal(status)
		}
	}
}

func TestParticipantInviteBatch(t *testing.T) {
	key := func(id string) string { return inviteDigest("owner\ncommunity\ng\n" + id) }
	rows := testdb.Rows(participantInvites, bson.M{"_id": key("b"), "participantId": "b", "token": "second"}, bson.M{"_id": key("a"), "participantId": "a", "token": "first", "claimedUserId": "user"})
	w, fail := testdb.Written(2), testdb.Failure()
	for _, tc := range []struct {
		steps []bson.D
		want  int
	}{
		{[]bson.D{fail}, 503}, {[]bson.D{w, fail}, 503}, {[]bson.D{w, testdb.Rows(participantInvites)}, 503}, {[]bson.D{w, rows, fail}, 503},
		{[]bson.D{w, rows, inviteAffiliate(), inviteEndpoint(), testdb.Rows("communityGroups")}, 200},
	} {
		db := testdb.Offline(t, append(inviteAdmin(), tc.steps...)...)
		got, code := CreateParticipantInvites(t.Context(), db.DB, bson.M{"userId": "owner"}, "owner", "community", "g", []string{" a ", "b"})
		if code != tc.want || len(db.Commands) != len(tc.steps)+2 {
			t.Fatal(code, len(db.Commands))
		}
		write := db.Commands[2]
		doc := write.Lookup("updates", "0", "u", "$setOnInsert").Document()
		token := doc.Lookup("token").StringValue()
		if !participantToken.MatchString(token) || doc.Lookup("tokenHash").StringValue() != inviteDigest(token) || write.Lookup("updates", "0", "q", "_id").StringValue() != key("a") || write.Lookup("ordered").Boolean() {
			t.Fatal(write)
		}
		if code == 200 {
			items := got["items"].([]bson.M)
			if len(items) != 2 || items[0]["id"] != "a" || items[0]["inviteUrl"] != "https://example.org/game?affiliate=ref&mode=dating&partnerInvite=first" || items[0]["claimed"] != true || items[1]["claimed"] != false {
				t.Fatal(items)
			}
		}
	}
}

func TestExternalLink(t *testing.T) {
	u := bson.M{"userId": "owner"}
	fail := testdb.Failure()
	event := testdb.Rows("events", bson.M{"creatorUserId": "owner", "sourceId": "g"})
	row := bson.M{"token": "saved"}
	for _, tc := range []struct {
		profile bson.M
		kind    string
		steps   []bson.D
		want    int
	}{
		{u, "other", nil, 400}, {nil, "community", nil, 401}, {u, "community", []bson.D{testdb.Rows("communityGroups")}, 404},
		{u, "community", append(inviteAdmin(), fail), 503},
		{u, "event", []bson.D{fail}, 503}, {u, "event", []bson.D{testdb.Rows("events")}, 404},
		{u, "event", []bson.D{event, inviteResult(row), fail}, 503},
		{u, "event", []bson.D{event, testdb.DuplicateKey(), testdb.Rows(participantInvites, row), inviteAffiliate(), inviteEndpoint(), watchOwner()}, 200},
	} {
		db := testdb.Offline(t, tc.steps...)
		got, status := ExternalLink(t.Context(), db.DB, tc.profile, tc.kind, "g")
		if status != tc.want || len(db.Commands) != len(tc.steps) || status == 200 && got["url"] != "https://example.org/game?affiliate=ref&partnerInvite=saved&mode=dating" {
			t.Fatal(tc.kind, status, len(db.Commands), got)
		}
	}
}
