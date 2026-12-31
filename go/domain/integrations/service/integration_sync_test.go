package service

import (
	"context"
	"errors"
	mediaapi "github.com/fssrepository/myscoutee-base/server/go/domain/media/api"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/fssrepository/myscoutee-backend/go/common/dto"
	"github.com/fssrepository/myscoutee-backend/go/internal/testdb"
	"github.com/fssrepository/myscoutee-base/server/go/domain/integrations/api"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/integrations/service"
	media "github.com/fssrepository/myscoutee-base/server/go/domain/media/service"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const importKey = "01234567-89ab-cdef-0123-456789abcdef"

func TestSyncItemValidationAndMapping(t *testing.T) {
	item := SyncItem{ID: new(importKey), Title: new("Trip"), Type: new("Accommodation"), Quantity: new(int32(1)), CapacityTotal: new(int32(8)), Routes: []string{"Paris"}, Subtitle: new("City"), StartAt: new("2026-07-01T10:00:00Z"), EndAt: new("2026-07-01T10:30:00Z"), CapacityMin: new(int32(1)), CapacityMax: new(int32(8))}
	for _, tc := range []struct {
		kind, reason string
		change       func(*SyncItem)
	}{
		{"asset", "title_required", func(i *SyncItem) { i.Title = nil }},
		{"asset", "valid_type_required", func(i *SyncItem) { i.Type = new("other") }},
		{"asset", "capacity_total_must_be_positive", func(i *SyncItem) { i.CapacityTotal = nil }},
		{"asset", "capacity_total_must_be_positive", func(i *SyncItem) { i.CapacityTotal = new(int32(0)) }},
		{"asset", "quantity_must_be_positive", func(i *SyncItem) { i.Quantity = nil }},
		{"asset", "quantity_must_be_positive", func(i *SyncItem) { i.Quantity = new(int32(0)) }},
		{"asset", "accommodation_location_required", func(i *SyncItem) { i.Routes = []string{" "} }},
		{"asset", "", func(i *SyncItem) { i.Type = new("Transport"); i.Routes = nil }},
		{"event", "subtitle_required", func(i *SyncItem) { i.Subtitle = nil }},
		{"event", "valid_start_and_end_required", func(i *SyncItem) { i.StartAt = nil }},
		{"event", "valid_start_and_end_required", func(i *SyncItem) { i.EndAt = nil }},
		{"event", "end_must_be_after_start", func(i *SyncItem) { i.EndAt = i.StartAt }},
		{"event", "capacity_min_must_be_non_negative", func(i *SyncItem) { i.CapacityMin = nil }},
		{"event", "capacity_min_must_be_non_negative", func(i *SyncItem) { i.CapacityMin = new(int32(-1)) }},
		{"event", "capacity_max_must_not_be_less_than_min", func(i *SyncItem) { i.CapacityMax = nil }},
		{"event", "capacity_max_must_not_be_less_than_min", func(i *SyncItem) { i.CapacityMax = new(int32(0)) }},
		{"event", "invalid_event_mode", func(i *SyncItem) { i.Mode = new("unknown") }},
		{"event", "invalid_mingle_configuration", func(i *SyncItem) { i.MingleConfiguration = &dto.MingleConfiguration{} }},
	} {
		changed := item
		tc.change(&changed)
		if reason := changed.validate(tc.kind, importKey, map[string]bool{}); reason != tc.reason {
			t.Errorf("%s got %s want %s", tc.kind, reason, tc.reason)
		}
	}
	for _, kind := range []string{"asset", "event"} {
		if err := item.validate(kind, importKey, map[string]bool{}); err != "" {
			t.Fatal(err)
		}
	}
	a := item.Asset("me", "internal", new("/image"))
	if a.UserID != "me" || a.Asset.ID != "internal" || a.Asset.Title != "Trip" || a.Asset.ImageURL != "/image" || a.Asset.CapacityTotal != 8 {
		t.Fatal(a)
	}
	e := item.Event("me", "internal", nil)
	if *e.Status != "A" || *e.Mode != "Casual" || *e.SubEventsEnabled || *e.CreatorUserID != "me" || e.ImageURL != nil {
		t.Fatal(e)
	}
	item.Mode, item.Status = new("Mingle"), new(" DRAFT ")
	cfg := dto.MingleConfiguration{GroupSize: new(int32(2)), PlannedRounds: new(int32(100)), RoundDurationMinutes: new(int32(240)), BreakDurationMinutes: new(int32(0)), RequireGenderBalance: new(false)}
	item.MingleConfiguration = &cfg
	if reason := item.validate("event", importKey, map[string]bool{}); reason != "" {
		t.Fatal(reason)
	}
	e = item.Event("me", "internal", nil)
	if *e.Status != "DR" || !*e.SubEventsEnabled || e.MingleConfiguration != &cfg {
		t.Fatal(e)
	}
	for _, change := range []func(*dto.MingleConfiguration){
		func(c *dto.MingleConfiguration) { c.GroupSize = nil },
		func(c *dto.MingleConfiguration) { c.GroupSize = new(int32(1)) },
		func(c *dto.MingleConfiguration) { c.PlannedRounds = new(int32(101)) },
		func(c *dto.MingleConfiguration) { c.RoundDurationMinutes = new(int32(0)) },
		func(c *dto.MingleConfiguration) { c.BreakDurationMinutes = new(int32(61)) },
		func(c *dto.MingleConfiguration) { c.RequireGenderBalance = nil },
	} {
		bad := cfg
		change(&bad)
		item.MingleConfiguration = &bad
		if reason := item.validate("event", importKey, map[string]bool{}); reason != "invalid_mingle_configuration" {
			t.Fatal(reason)
		}
	}
}

func TestImportUsesOwnerScopedMappingsAndRetries(t *testing.T) {
	item := &SyncItem{ID: new(" " + strings.ToUpper(importKey) + " "), Title: new("Trip"), Type: new("Transport"), Quantity: new(int32(1)), CapacityTotal: new(int32(8))}
	mapping := testdb.Rows(externalIDs, bson.M{"externalId": importKey, "internalId": "saved"})
	empty := testdb.Rows(externalIDs)
	allocation := bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: bson.M{"internalId": "saved"}}}
	for _, tc := range []struct {
		name, kind     string
		replies        []bson.D
		save, status   int
		result, reason string
	}{
		{"known campaign", "campaign", []bson.D{mapping, testdb.Rows("campaigns", bson.M{"_id": "saved"})}, 0, 200, "existing", ""},
		{"known asset", "asset", []bson.D{mapping, testdb.Rows("assets", bson.M{"assetId": "saved"})}, 0, 200, "existing", ""},
		{"orphaned mapping", "asset", []bson.D{mapping, testdb.Rows("assets")}, 200, 200, "created", ""},
		{"concurrent campaign", "campaign", []bson.D{empty, allocation, testdb.Rows("campaigns", bson.M{"_id": "saved"})}, 409, 200, "existing", ""},
		{"missing after conflict", "campaign", []bson.D{empty, allocation, testdb.Rows("campaigns")}, 409, 503, "", ""},
		{"lookup", "asset", []bson.D{testdb.Failure()}, 0, 503, "", ""},
		{"read", "asset", []bson.D{mapping, testdb.Failure()}, 0, 503, "", ""},
		{"allocation", "asset", []bson.D{empty, testdb.Failure()}, 0, 503, "", ""},
		{"save", "asset", []bson.D{empty, allocation}, 502, 502, "", ""},
		{"unavailable asset", "asset", []bson.D{empty, allocation}, 403, 200, "rejected", "create_failed"},
		{"unavailable campaign", "campaign", []bson.D{empty, allocation}, 403, 200, "rejected", "not_allowed_or_invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := testdb.Offline(t, tc.replies...)
			calls := 0
			got, status := Import(t.Context(), f.DB, "owner", tc.kind, []*SyncItem{item, item, nil, {}}, nil, media.Storage{}, func(in *SyncItem, id string, image *string) (string, int) {
				calls++
				if in != item || id != "saved" || image != nil {
					t.Fatal(in, id, image)
				}
				return id, tc.save
			})
			if status != tc.status || (calls == 1) != (tc.save != 0) || calls > 1 || len(f.Commands) != len(tc.replies) {
				t.Fatal(status, calls, len(f.Commands))
			}
			filter := f.Commands[0].Lookup("filter").Document()
			if filter.Lookup("ownerUserId").StringValue() != "owner" || filter.Lookup("resourceType").StringValue() != tc.kind || filter.Lookup("externalId", "$in", "0").StringValue() != importKey {
				t.Fatal(filter)
			}
			if status != 200 {
				return
			}
			rows := got["items"].([]bson.M)
			if rows[0]["result"] != tc.result || rows[0]["id"] != importKey || rows[1]["error"] != "duplicate_id_in_batch" || rows[2]["error"] != "item_required" || rows[3]["error"] != "id_must_be_uuid" {
				t.Fatal(rows)
			}
			if tc.reason != "" && rows[0]["error"] != tc.reason || tc.reason == "" && rows[0]["externalId"] != "saved" {
				t.Fatal(rows[0])
			}
		})
	}
	for _, items := range [][]*SyncItem{nil, make([]*SyncItem, base.MaxBatch+1), {item}} {
		if _, status := Import(t.Context(), nil, "owner", "asset", items, map[string]media.Upload{"wrong": {}}, media.Storage{}, nil); status != 400 {
			t.Fatal(status)
		}
	}
	f := testdb.Offline(t, empty, allocation)
	got, status := Import(t.Context(), f.DB, "owner", "asset", []*SyncItem{item}, map[string]media.Upload{importKey: {}}, media.Storage{}, nil)
	if status != 200 || got["items"].([]bson.M)[0]["error"] != "image_upload_failed" {
		t.Fatal(status, got)
	}
}

func TestWatchRequestAndOwnerFilter(t *testing.T) {
	t.Setenv("INTEGRATION_WEBHOOK_ALLOW_HTTP", "false")
	t.Setenv("INTEGRATION_WEBHOOK_ALLOW_PRIVATE_ADDRESSES", "false")
	id := &api.IntegrationClientIdentity{OwnerUserID: "owner", TokenID: "token", ClientID: "app"}
	for _, body := range []string{`{"enabled":false} {}`, `{"events":["unknown"]}`, `{"callbackUrl":"https://127.0.0.1/notify"}`, `{"callbackUrl":"http://example.test/notify"}`, `{"callbackUrl":"https://user@host/notify"}`} {
		invalid := testdb.Offline(t)
		if _, status := ConfigureWatch(t.Context(), invalid.DB, id, strings.NewReader(body)); status != 400 || len(invalid.Commands) != 0 {
			t.Fatal(body, status)
		}
	}
	if got, ok := watchTypes([]string{base.EventEncounters, base.EventEncounters, base.AssetChanged}); !ok || !slices.Equal(got, []string{base.EventEncounters, base.AssetChanged}) {
		t.Fatal(got)
	}
	const enable = `{"callbackUrl":"https://192.0.2.1/notify"}`
	const disable = `{"enabled":false}`
	t.Setenv("INTEGRATION_WEBHOOK_ALLOW_PRIVATE_ADDRESSES", "true")
	for _, tc := range []struct {
		body   string
		result bson.D
		status int
	}{
		{enable, testdb.Written(1), 200}, {enable, testdb.DuplicateKey(), 409}, {enable, testdb.Failure(), 503},
		{disable, testdb.Written(1), 200}, {disable, testdb.Failure(), 503},
	} {
		f := testdb.Offline(t, tc.result)
		result, status := ConfigureWatch(t.Context(), f.DB, id, strings.NewReader(tc.body))
		if status != tc.status || status == 200 && result["enabled"] != (tc.body == enable) {
			t.Fatal(result, status)
		}
		filter := f.Commands[0].Lookup("updates", "0", "q").Document()
		if filter.Lookup("tokenId").StringValue() != "token" || filter.Lookup("ownerUserId").StringValue() != "owner" || filter.Lookup("clientId").StringValue() != "app" {
			t.Fatal(filter)
		}
	}
}

type importStorage struct{ fail bool }

func (s importStorage) StoreImageSet(_ context.Context, owner, entity string, file media.Upload, imported bool) (*mediaapi.StoredImageSet, error) {
	if s.fail || owner != "owner" || entity != "asset-saved" || file.Name != "photo" || !imported {
		return nil, errors.New("image error")
	}
	return &mediaapi.StoredImageSet{ImageURL: "stored"}, nil
}

func TestImportImages(t *testing.T) {
	item := &SyncItem{ID: new(importKey), Title: new("Trip"), Type: new("Transport"), Quantity: new(int32(1)), CapacityTotal: new(int32(8))}
	batch := []*SyncItem{item}
	images := map[string]media.Upload{}
	for i := 0; i <= base.MaxBatch; i++ {
		images[strconv.Itoa(i)] = media.Upload{}
	}
	if _, code := Import(t.Context(), nil, "owner", "asset", batch, images, nil, nil); code != 400 {
		t.Fatal(code)
	}
	if got, code := Import(t.Context(), nil, "owner", "asset", []*SyncItem{nil}, nil, nil, nil); code != 200 || got["items"].([]bson.M)[0]["result"] != "rejected" {
		t.Fatal(code, got)
	}
	images = map[string]media.Upload{importKey: {Name: "photo"}}
	empty := testdb.Offline(t, testdb.Rows(externalIDs), bson.D{{Key: "ok", Value: 1}, {Key: "value", Value: bson.M{}}})
	if _, code := Import(t.Context(), empty.DB, "owner", "asset", batch, images, nil, nil); code != 503 {
		t.Fatal(code)
	}
	for _, fail := range []bool{false, true} {
		db := testdb.Offline(t, testdb.Rows(externalIDs, bson.M{"externalId": importKey, "internalId": "saved"}), testdb.Rows("assets", bson.M{}))
		got, code := Import(t.Context(), db.DB, "owner", "asset", batch, images, importStorage{fail}, func(in *SyncItem, id string, image *string) (string, int) {
			if fail || image == nil || *image != "stored" || id != "saved" {
				t.Fatal(image, id)
			}
			return id, 200
		})
		if fail && code != 503 || !fail && (code != 200 || got["items"].([]bson.M)[0]["result"] != "created") {
			t.Fatal(code, got)
		}
	}
}
