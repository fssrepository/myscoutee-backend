package api

import (
	"context"
	"errors"
	"slices"
	"testing"

	jobs "github.com/fssrepository/myscoutee-base/server/go/domain/notifications/service"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

func TestWorkspaceCriteriaSeparatesGlobalAndGroupJobs(t *testing.T) {
	directory := jobs.Routing{Workspaces: func(_ context.Context, _ *mongo.Database, ids []string) (map[string]jobs.Workspace, error) {
		if ids != nil {
			t.Fatalf("expected full workspace directory, got %v", ids)
		}
		return map[string]jobs.Workspace{"a": {BaseID: "work"}, "b": {BaseID: "community"}, "other": {}}, nil
	}}
	work := "work"
	for _, tc := range []struct {
		group *string
		op    string
		want  []string
	}{{nil, "$nin", []string{"a", "b"}}, {&work, "$in", []string{"a"}}} {
		filter, err := WorkspaceCriteria(t.Context(), nil, tc.group, directory)
		if err != nil {
			t.Fatal(err)
		}
		ids := filter[tc.op].([]string)
		slices.Sort(ids)
		if !slices.Equal(ids, tc.want) {
			t.Fatal(filter)
		}
	}
	failure := errors.New("directory unavailable")
	directory.Workspaces = func(context.Context, *mongo.Database, []string) (map[string]jobs.Workspace, error) {
		return nil, failure
	}
	if filter, err := WorkspaceCriteria(t.Context(), nil, nil, directory); filter != nil || !errors.Is(err, failure) {
		t.Fatal(filter, err)
	}
}
