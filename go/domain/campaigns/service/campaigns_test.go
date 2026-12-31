package service

import (
	"errors"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"reflect"
	"testing"
)

func campaignViewer() bson.M {
	return bson.M{"accountUserId": "account", "workspaceGroupId": "space", "userId": "me", "locationCoordinates": bson.M{"latitude": 0, "longitude": 0}}
}
func campaignRow(id, owner, status string) bson.M {
	return bson.M{"_id": id, "ownerUserId": owner, "workspaceGroupId": "space", "status": status}
}

func TestEventCampaignRequiresActiveWorkProfileAndOwnPublication(t *testing.T) {
	viewer := campaignViewer()
	group := func(kind string) bson.D {
		return testdb.Rows("communityGroups", bson.M{"groupType": kind, "policy": bson.M{"workspace": true}})
	}
	member := testdb.Rows("activityMembers", bson.M{"role": "Member"})
	profile := testdb.Rows("users", viewer)
	work := group("work")
	for _, tc := range []struct {
		name  string
		actor bson.M
		code  int
		steps []bson.D
	}{
		{"missing", nil, 401, nil}, {"no account", bson.M{}, 403, nil}, {"no workspace", bson.M{"accountUserId": "account"}, 403, nil},
		{"unavailable", viewer, 503, []bson.D{testdb.Failure()}}, {"missing group", viewer, 403, []bson.D{testdb.Rows("communityGroups")}},
		{"wrong type", viewer, 403, []bson.D{group("community"), member, profile}},
		{"missing profile", viewer, 409, []bson.D{work, member, testdb.Rows("users")}},
		{"lookup failure", viewer, 503, []bson.D{work, member, profile, testdb.Failure()}},
		{"other owner", viewer, 403, []bson.D{work, member, profile, testdb.Rows(campaigns, campaignRow("c", "other", "published"))}},
		{"own draft", viewer, 403, []bson.D{work, member, profile, testdb.Rows(campaigns, campaignRow("c", "me", "draft"))}},
		{"own published", viewer, 200, []bson.D{work, member, profile, testdb.Rows(campaigns, campaignRow("c", "me", "published"))}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			if code := ValidateEventCampaign(t.Context(), db.DB, tc.actor, "c"); code != tc.code || len(db.Commands) != len(tc.steps) {
				t.Fatal(code, db.Commands)
			}
		})
	}
}

func TestCampaignDetailAndOrganizerContact(t *testing.T) {
	viewer := campaignViewer()
	other := testdb.Rows(campaigns, campaignRow("c", "other", "published"))
	owner := testdb.Rows("users", bson.M{"userId": "other"})
	votes := testdb.Rows("userRates", bson.M{"ownerUserId": "me", "mode": "single", "campaignId": "c", "scoreGiven": 4.5})
	for _, tc := range []struct {
		name  string
		code  int
		steps []bson.D
	}{
		{"missing", 404, []bson.D{testdb.Rows(campaigns)}}, {"read owner", 503, []bson.D{other, testdb.Failure()}}, {"hidden", 404, []bson.D{other, testdb.Rows("users")}},
		{"read rating", 503, []bson.D{other, owner, testdb.Failure()}}, {"rated", 200, []bson.D{other, owner, votes}},
		{"own", 200, []bson.D{testdb.Rows(campaigns, campaignRow("c", "me", "draft")), testdb.Rows("users", viewer)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			item, code := Detail(t.Context(), db.DB, viewer, "c")
			if code != tc.code || len(db.Commands) != len(tc.steps) || tc.name == "rated" && item["viewerRating"] != 4.5 {
				t.Fatal(code, item, db.Commands)
			}
			if db.Commands[0].Lookup("filter", "workspaceGroupId").StringValue() != "space" {
				t.Fatal(db.Commands)
			}
		})
	}
	db := testdb.Offline(t, testdb.Failure(), testdb.Rows(campaigns), other, testdb.Rows("userRates", bson.M{"n": 1}))
	for i := range 3 {
		row, positive, err := OrganizerContact(t.Context(), db.DB, "c", "me", "space")
		if (err != nil) != (i == 0) || (row != nil) != (i == 2) || positive != (i == 2) {
			t.Fatal(i, row, positive, err)
		}
	}
	if db.Commands[2].Lookup("filter", "ownerUserId", "$ne").StringValue() != "me" {
		t.Fatal(db.Commands)
	}
}

func TestCampaignPagesRankVisibleOwnersBeforeLoadingRecords(t *testing.T) {
	viewer := campaignViewer()
	candidate := func(id, owner, updated string) bson.M {
		return bson.M{"_id": id, "ownerUserId": owner, "updatedAtIso": updated, "title": "Blue"}
	}
	records := testdb.Rows(campaigns, candidate("e", "unknown", "2"), candidate("b", "near", "1"), candidate("d", "far", "2"), candidate("c", "unknown", "3"), candidate("a", "near", "1"), candidate("hidden", "absent", "8"), bson.M{"title": "red"})
	owners := testdb.Rows("users", bson.M{"userId": "unknown"}, bson.M{"userId": "near", "locationCoordinates": viewer["locationCoordinates"]}, bson.M{"userId": "far", "locationCoordinates": bson.M{"latitude": 5, "longitude": 3}})
	for _, tc := range []struct{ sort, want1, want2 string }{{"distance", "a", "b"}, {"recent", "c", "d"}} {
		db := testdb.Offline(t, records, owners, testdb.Rows(campaigns, candidate("d", "far", "2"), candidate("c", "unknown", "3"), candidate("b", "near", "1"), candidate("a", "near", "1")), testdb.Rows("userRates"))
		page, code := Page(t.Context(), db.DB, viewer, Query{Scope: "discover", Search: " BLUE ", Kind: "work", Category: "other", Sort: tc.sort, Size: 2})
		if code != 200 || page["total"] != 5 || page["nextCursor"] != "2" {
			t.Fatal(code, page)
		}
		items := page["items"].([]bson.M)
		if len(items) != 2 || items[0]["id"] != tc.want1 || items[1]["id"] != tc.want2 {
			t.Fatal(page)
		}
		filter := db.Commands[2].Lookup("filter").Document()
		if filter.Lookup("ownerUserId", "$ne").StringValue() != "me" || filter.Lookup("category").StringValue() != "other" || filter.Lookup("kind", "$in", "1").StringValue() != "both" || filter.Lookup("_id", "$in", "0").StringValue() != tc.want1 || !filter.Lookup("_id", "$in", "2").IsZero() {
			t.Fatal(filter)
		}
	}
}

func TestCampaignPageFailuresAndConcurrentChanges(t *testing.T) {
	viewer := campaignViewer()
	rows := testdb.Rows(campaigns, campaignRow("a", "me", "draft"), campaignRow("b", "me", "draft"))
	owners := testdb.Rows("users", viewer)
	empty := testdb.Rows(campaigns)
	fail := testdb.Failure()
	partial := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(9), "ns": "test.campaigns", "firstBatch": bson.A{}}}}
	for _, tc := range []struct {
		name  string
		q     Query
		code  int
		steps []bson.D
	}{
		{"bad cursor", Query{Cursor: "xx"}, 400, []bson.D{empty}},
		{"metadata", Query{}, 503, []bson.D{fail}},
		{"next batch", Query{}, 503, []bson.D{partial, fail}},
		{"owners", Query{}, 503, []bson.D{rows, fail}},
		{"detail", Query{}, 503, []bson.D{rows, owners, fail}},
		{"votes", Query{}, 503, []bson.D{rows, owners, rows, fail}},
		{"past end", Query{Scope: "all", Kind: "both", Cursor: "20"}, 200, []bson.D{rows, owners}},
		{"changed owner and removed", Query{Scope: "own", Status: "draft", Size: 5}, 200, []bson.D{rows, owners, testdb.Rows(campaigns, campaignRow("a", "else", "draft")), testdb.Rows("userRates")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			page, code := Page(t.Context(), db.DB, viewer, tc.q)
			if code != tc.code || code == 200 && len(page["items"].([]bson.M)) != 0 {
				t.Fatal(code, page, db.Commands)
			}
			if tc.q.Status != "" && db.Commands[0].Lookup("filter", "status").StringValue() != "draft" {
				t.Fatal(db.Commands)
			}
		})
	}
}

func TestCampaignHistoryMergesChatsAndRatingsAndBreaksTiesByID(t *testing.T) {
	viewer := campaignViewer()
	const early = "2025-01-01T00:00:00Z"
	const late = "2026-01-01T00:00:00Z"
	owner := testdb.Rows("users", bson.M{"userId": "other"})
	votes := testdb.Rows("userRates", bson.M{"campaignId": "a", "createdDate": late})
	chats := testdb.Rows("chats", bson.M{"ownerId": "a", "dateIso": early}, bson.M{"ownerId": "b", "dateIso": late}, bson.M{"ownerId": "c", "dateIso": early}, bson.M{"dateIso": late}, bson.M{})
	records := testdb.Rows(campaigns, campaignRow("c", "me", "draft"), campaignRow("b", "other", "published"), campaignRow("a", "me", "published"), campaignRow("stale", "me", "draft"))
	fail := testdb.Failure()
	for _, tc := range []struct {
		name, cursor string
		code         int
		steps        []bson.D
	}{
		{"lookup", "", 503, []bson.D{fail}}, {"hidden", "", 404, []bson.D{testdb.Rows("users")}}, {"negative", "-1", 400, []bson.D{owner}},
		{"votes", "", 503, []bson.D{owner, fail}}, {"chats", "", 503, []bson.D{owner, votes, fail}}, {"campaigns", "", 503, []bson.D{owner, votes, chats, fail}},
		{"items", "", 503, []bson.D{owner, votes, chats, records, fail}}, {"ranked", "0", 200, []bson.D{owner, votes, chats, records, records}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Offline(t, tc.steps...)
			page, code := History(t.Context(), db.DB, viewer, "other", tc.cursor, 2)
			if code != tc.code || len(db.Commands) != len(tc.steps) {
				t.Fatal(code, page, db.Commands)
			}
			if code == 200 {
				items := page["items"].([]bson.M)
				if page["total"] != 3 || page["nextCursor"] != "2" || len(items) != 2 || items[0]["campaign"].(bson.M)["id"] != "a" || items[1]["campaign"].(bson.M)["id"] != "b" {
					t.Fatal(page)
				}
			}
		})
	}
}

// A document returned by a custom database codec may not round-trip through
// the default BSON encoder used when revalidating stored attachments.
func TestCampaignCodecFailuresStopBeforeWrites(t *testing.T) {
	for _, stage := range []string{"page decode", "attachment encode"} {
		t.Run(stage, func(t *testing.T) {
			fixture := testdb.Offline(t, testdb.Rows(campaigns, campaignRow("c", "me", "draft")))
			registry := bson.NewRegistry()
			kind := reflect.TypeFor[bson.M]()
			original, err := registry.LookupDecoder(kind)
			if err != nil {
				t.Fatal(err)
			}
			registry.RegisterTypeDecoder(kind, bson.ValueDecoderFunc(func(ctx bson.DecodeContext, r bson.ValueReader, v reflect.Value) error {
				if stage == "page decode" {
					return errors.New("invalid campaign metadata")
				}
				if err := original.DecodeValue(ctx, r, v); err != nil {
					return err
				}
				v.Interface().(bson.M)["attachments"] = make(chan int)
				return nil
			}))
			db := fixture.DB.Client().Database("test", options.Database().SetRegistry(registry))
			var code int
			if stage == "page decode" {
				_, code = Page(t.Context(), db, campaignViewer(), Query{})
			} else {
				q := validCampaign()
				q.ID = new("c")
				_, code = Save(t.Context(), db, campaignViewer(), q)
			}
			if code != 503 || len(fixture.Commands) != 1 {
				t.Fatal(code, fixture.Commands)
			}
		})
	}
}
