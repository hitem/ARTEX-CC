package mcpserver

// Fork addition: a tool call from a run box runs against the run's own engagement (the context
// value set by the run-token gate, tools.RunTask), not the active one. Each engagement's tools are
// built once, exactly as switch_engagement builds them, and kept. Calls from other clients and
// from runs on the active engagement are unchanged.

import (
	"context"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

// toolForRun returns the tool to run for a call, and false when the call stays on the active one.
func (s *Server) toolForRun(ctx context.Context, name string) (tools.Tool, bool) {
	task := tools.RunTask(ctx)
	if task <= 0 || s.store == nil {
		return tools.Tool{}, false
	}
	active, _ := s.ActiveEngagement()
	if task == active {
		return tools.Tool{}, false
	}
	reg, err := s.runRegistry(ctx, task)
	if err != nil || reg == nil {
		return tools.Tool{}, false
	}
	return reg.Lookup(name)
}

func (s *Server) runRegistry(ctx context.Context, task int64) (*tools.Registry, error) {
	s.runRegMu.Lock()
	defer s.runRegMu.Unlock()
	if reg, ok := s.runRegs[task]; ok {
		return reg, nil
	}
	eng, err := s.store.GetEngagement(ctx, task)
	if err != nil || eng == nil {
		return nil, err
	}
	reg := tools.NewRegistry()
	tools.RegisterAll(reg, s.store, eng.ID, eng.ExplorationID)
	if s.evidence != nil {
		tools.RegisterEvidenceTools(reg, s.evidence, s.store, eng.ID)
	}
	if s.traffic != nil {
		tools.RegisterTrafficTools(reg, s.traffic, s.store, eng.ID, eng.ExplorationID)
	}
	if s.runRegs == nil {
		s.runRegs = map[int64]*tools.Registry{}
	}
	s.runRegs[task] = reg
	return reg, nil
}
