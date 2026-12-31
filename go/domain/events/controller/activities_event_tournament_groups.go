package controller

import (
	"cmp"
	"encoding/json"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/dto"
	"github.com/fssrepository/myscoutee-backend/go/domain/events/service"
	"github.com/fssrepository/myscoutee-base/server/go/common/bootstrap"
	account "github.com/fssrepository/myscoutee-base/server/go/domain/accounts/service"
	"net/http"
	"strings"
)

func registerTournamentGroups(mux *http.ServeMux, a eventAuth) {
	const base = "/activities/events/tournament-groups"
	mux.HandleFunc("POST "+base+"/group", a.Require(changeGroup(false)))
	mux.HandleFunc("POST "+base+"/group/delete", a.Require(changeGroup(true)))
	mux.HandleFunc("GET "+base, a.Require(tournamentGroups(false)))
	mux.HandleFunc("GET "+base+"/stage-groups", a.Require(tournamentGroups(true)))
}
func tournamentGroups(stage bool) func(http.ResponseWriter, *http.Request, account.Accounts, *account.Principal) {
	return func(w http.ResponseWriter, r *http.Request, a account.Accounts, p *account.Principal) {
		q := r.URL.Query()
		if !q.Has("eventId") || stage && !q.Has("stageId") || !stage && !q.Has("userId") {
			w.WriteHeader(400)
			return
		}
		id, viewer := strings.TrimSpace(q.Get("eventId")), strings.TrimSpace(q.Get("userId"))
		actor, _ := p.User["userId"].(string)
		var result any
		var err error
		if stage {
			slot, sub := strings.TrimSpace(q.Get("slotId")), strings.TrimSpace(q.Get("stageId"))
			groups, groupErr := service.TournamentStageGroups(r.Context(), a.DB, id, slot, sub, viewer)
			result, err = groups, groupErr
			if err == nil && q.Get("view") == "snapshot" {
				snapshot := dto.EventTournamentStageSnapshot{Groups: groups}
				// Standings are optional. A failed board must not hide the groups.
				if board, boardErr := service.Leaderboard(r.Context(), a.DB, p.User, cmp.Or(slot, id), sub); boardErr == nil {
					snapshot.Leaderboard = &board
				}
				result = snapshot
			}
		} else {
			result, err = service.TournamentGroups(r.Context(), a.DB, id, actor, viewer)
		}
		if err != nil {
			w.WriteHeader(503)
			return
		}
		bootstrap.JSON(w, 200, result)
	}
}

func changeGroup(remove bool) func(http.ResponseWriter, *http.Request, account.Accounts, *account.Principal) {
	return func(w http.ResponseWriter, r *http.Request, a account.Accounts, p *account.Principal) {
		var req dto.EventTournamentGroupUpsertRequest
		decoder := json.NewDecoder(r.Body)
		if remove {
			var d dto.EventTournamentGroupDeleteRequest
			if decoder.Decode(&d) != nil {
				w.WriteHeader(400)
				return
			}
			req = dto.EventTournamentGroupUpsertRequest{EventID: d.EventID, SubEventID: d.SubEventID, GroupID: d.GroupID, SlotID: d.SlotID}
		} else if decoder.Decode(&req) != nil {
			w.WriteHeader(400)
			return
		}
		actor, _ := p.User["userId"].(string)
		result, code := service.ChangeTournamentGroup(r.Context(), a.DB, actor, req, remove, LifecycleWork())
		if code != 200 {
			w.WriteHeader(code)
			return
		}
		bootstrap.JSON(w, 200, result)
	}
}
