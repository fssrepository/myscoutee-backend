package controller

import (
	"context"
	"encoding/json"
	assets "github.com/fssrepository/myscoutee-backend/go/domain/assets/controller"
	assetdto "github.com/fssrepository/myscoutee-backend/go/domain/assets/dto"
	campaigns "github.com/fssrepository/myscoutee-backend/go/domain/campaigns/service"
	events "github.com/fssrepository/myscoutee-backend/go/domain/events/controller"
	eventdto "github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/integrations/service"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	"github.com/fssrepository/myscoutee-base/server/go/common/redis"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"github.com/fssrepository/myscoutee-base/server/go/domain/integrations/config"
	base "github.com/fssrepository/myscoutee-base/server/go/domain/integrations/controller"
	media "github.com/fssrepository/myscoutee-base/server/go/domain/media/service"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
)

type importRequest struct {
	Items []*service.SyncItem `json:"items"`
}

func parseImport(r *http.Request) (importRequest, map[string]media.Upload, int) {
	var batch importRequest
	images := map[string]media.Upload{}
	mimeType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return batch, nil, 415
	}
	body := http.MaxBytesReader(nil, r.Body, 10<<20)
	switch mimeType {
	case "application/json":
		if bootstrap.DecodeJSON(body, &batch) != nil {
			return batch, nil, 400
		}
	case "multipart/form-data":
		parts := multipart.NewReader(body, params["boundary"])
		hasRequest := false
		for {
			part, err := parts.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return batch, nil, 400
			}
			data, err := io.ReadAll(part)
			if err != nil {
				return batch, nil, 400
			}
			if part.FormName() == "request" {
				if hasRequest || json.Unmarshal(data, &batch) != nil {
					return batch, nil, 400
				}
				hasRequest = true
				continue
			}
			id := service.ItemID(part.FormName())
			if _, duplicate := images[id]; duplicate || part.FileName() == "" {
				return batch, nil, 400
			}
			images[id] = media.Upload{Name: part.FileName(), ContentType: part.Header.Get("Content-Type"), Data: data}
		}
		if !hasRequest {
			return batch, nil, 400
		}
	default:
		return batch, nil, 415
	}
	return batch, images, 200
}

func importBatch(kind string, client redis.Client, store media.ObjectStore) base.ClientHandler {
	return func(c *config.Client, r *http.Request) (bson.M, int) {
		if c.Admin || c.Operator {
			return nil, 403
		}
		ctx, db, owner := r.Context(), c.Accounts.DB, c.OwnerUserID
		batch, images, status := parseImport(r)
		if status != 200 {
			return nil, status
		}
		var create service.CreateResource
		switch kind {
		case "asset":
			work := assets.LifecycleWork(c.Accounts.Roles().Outbox)
			create = assetCreator(ctx, c, owner, work.Upsert)
		case "event":
			create = eventCreator(ctx, c, owner, client, events.SyncEvent)
		case "campaign":
			actor, status := campaigns.Actor(ctx, db, c.Profile)
			if status != 200 {
				return nil, status
			}
			owner, _ = actor["userId"].(string)
			if owner == "" {
				return nil, 403
			}
			create = campaignCreator(ctx, db, actor, campaigns.CreateImported)
		default:
			return nil, 400
		}
		return service.Import(ctx, db, owner, kind, batch.Items, images, media.Storage{Store: store, Demo: c.Accounts.Demo}, create)
	}
}

func assetCreator(ctx context.Context, c *config.Client, owner string, save func(context.Context, bson.M, assetdto.AssetUpsertRequest) (*assetdto.Asset, int)) service.CreateResource {
	return func(item *service.SyncItem, id string, image *string) (string, int) {
		saved, code := save(ctx, c.Profile, item.Asset(owner, id, image))
		if saved == nil {
			return "", code
		}
		return saved.ID, code
	}
}

func eventCreator(ctx context.Context, c *config.Client, owner string, client redis.Client, save func(context.Context, account.Accounts, bson.M, redis.Client, *eventdto.EventSyncRequest) (*eventdto.Event, int)) service.CreateResource {
	return func(item *service.SyncItem, id string, image *string) (string, int) {
		saved, code := save(ctx, c.Accounts, c.Profile, client, item.Event(owner, id, image))
		if saved == nil || saved.ID == nil {
			return "", code
		}
		return *saved.ID, code
	}
}

func campaignCreator(ctx context.Context, db *mongo.Database, actor bson.M, save func(context.Context, *mongo.Database, bson.M, campaigns.SaveRequest, string) int) service.CreateResource {
	return func(item *service.SyncItem, id string, image *string) (string, int) {
		if item.Kind == nil || item.Category == nil {
			return "", 400
		}
		urls := []*string{}
		if image != nil {
			urls = append(urls, image)
		}
		req := campaigns.SaveRequest{Title: *item.Title, Description: item.Description, Category: *item.Category, Kind: *item.Kind, ImageURLs: urls}
		return id, save(ctx, db, actor, req, id)
	}
}
