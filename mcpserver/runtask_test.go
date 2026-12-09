package mcpserver

import (
	"context"
	"testing"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

type runTaskStore struct{ tools.Store }

func (runTaskStore) GetEngagement(_ context.Context, id int64) (*tools.EngagementDetail, error) {
	if id == 42 {
		return &tools.EngagementDetail{EngagementSummary: tools.EngagementSummary{ID: 42, ExplorationID: 200}}, nil
	}
	return nil, nil
}

func TestToolForRun(t *testing.T) {
	s := New(tools.NewRegistry(), WithEngagement(runTaskStore{}, 1, 100))
	ctx := context.Background()
	if _, ok := s.toolForRun(ctx, "report_finding"); ok {
		t.Fatal("a call without a run was rerouted")
	}
	if _, ok := s.toolForRun(tools.WithRunTask(ctx, 1), "report_finding"); ok {
		t.Fatal("a run on the active engagement was rerouted")
	}
	if _, ok := s.toolForRun(tools.WithRunTask(ctx, 99), "report_finding"); ok {
		t.Fatal("a run on an unknown engagement was rerouted")
	}
	tool, ok := s.toolForRun(tools.WithRunTask(ctx, 42), "report_finding")
	if !ok || tool.Name != "report_finding" {
		t.Fatalf("run on engagement 42 not rerouted: %v %q", ok, tool.Name)
	}
	if s.runRegs[42] == nil {
		t.Fatal("engagement 42's tools were not kept")
	}
	if task, _ := s.ActiveEngagement(); task != 1 {
		t.Fatalf("the active engagement moved to %d", task)
	}
}
