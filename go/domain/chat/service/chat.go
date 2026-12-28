package service

import (
	"context"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/fssrepository/myscoutee-base/server/go/common/util"
	"github.com/fssrepository/myscoutee-base/server/go/domain/chat/mapper"
	"github.com/fssrepository/myscoutee-base/server/go/domain/chat/repository"
	chats "github.com/fssrepository/myscoutee-base/server/go/domain/chat/service"
	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
)

// The share picker needs all active selections from this sender, including older shares.
func SharedMessages(ctx context.Context, c chats.Chats, id, kind string) ([]bson.M, int) {
	snapshot, status := c.Require(ctx, id)
	if status != 200 {
		return nil, status
	}
	if kind != "event" && kind != "asset" {
		return nil, 400
	}
	viewer := mapper.Text(snapshot.Actor, "userId")
	messages, err := repository.ActiveShares(ctx, c.DB, snapshot.Viewer.ChatID, viewer, kind)
	if err != nil {
		return nil, 503
	}
	profiles, err := c.Profiles(ctx, mapper.ProfileIDs(messages))
	if err != nil {
		return nil, 503
	}
	profiles[viewer] = snapshot.Actor
	result := make([]bson.M, len(messages))
	for i := range messages {
		result[i] = mapper.Message(&messages[i], viewer, profiles, c.SystemText)
	}
	return result, 200
}

func AddContactChatMembers(ctx context.Context, c chats.Chats, id string, requested []string) (bson.M, int) {
	snapshot, status := c.Require(ctx, id)
	if status != 200 {
		return nil, status
	}
	chat := snapshot.Viewer
	actor := mapper.Text(snapshot.Actor, "userId")
	if chat.ChannelType != "contact" || mapper.Text(snapshot.Actor, "accountUserId") != "" && mapper.Text(snapshot.Actor, "accountUserId") != actor {
		return nil, 403
	}
	for _, raw := range requested {
		if strings.TrimSpace(raw) == "" {
			return nil, 400
		}
	}
	targets := util.DistinctIDs(requested)
	if len(targets) > 100 {
		return nil, 400
	}
	if len(targets) == 0 {
		return c.ByID(ctx, chat.ChatID)
	}
	if !slices.Contains(chat.MemberIDs, actor) {
		return nil, 403
	}
	additions := slices.DeleteFunc(targets, func(id string) bool {
		return slices.Contains(chat.MemberIDs, id) || slices.Contains(chat.PendingMemberIDs, id)
	})
	if len(additions) > 0 {
		box := jobs.Outbox{DB: c.DB, Routing: c.Notifications, Demo: c.Demo, Firebase: c.Firebase}
		if _, status := chats.RequestRoomMembers(ctx, box, actor, chat.ChatID, chat.MemberIDs, additions, ""); status != 200 {
			return nil, status
		}
	}
	return c.ByID(ctx, chat.ChatID)
}
