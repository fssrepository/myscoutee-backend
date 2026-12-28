package config

import (
	contacts "github.com/fssrepository/myscoutee-backend/go/domain/accounts/repository"
	profile "github.com/fssrepository/myscoutee-backend/go/domain/accounts/service"
	chatmessages "github.com/fssrepository/myscoutee-backend/go/domain/chat/api"
	chataccess "github.com/fssrepository/myscoutee-backend/go/domain/chat/service"
	chats "github.com/fssrepository/myscoutee-base/server/go/domain/chat/service"
)

func Presentation() chats.Presentation {
	return chats.Presentation{PresentPage: chataccess.PresentPage, Moderate: chataccess.CanModerate, SystemText: chatmessages.SystemText, ArchivedNotice: chatmessages.ArchivedNotice, Channels: chataccess.Channels, MemberPage: chataccess.Members, Counters: profile.ChatCounters, Restrict: chataccess.Allows, SavedContacts: contacts.SavedContacts, RefreshContactCounts: profile.RefreshContactCounts}
}
