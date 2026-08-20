package agents

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
)

type Registry struct {
	agents      map[string]CodingAgent
	defaultName string
}

// NewRegistry collects already-constructed adapters. Production supplies the
// single local Codex adapter; tests may supply deterministic fakes.
func NewRegistry(defaultName string, configured ...CodingAgent) (*Registry, error) {
	if strings.TrimSpace(defaultName) == "" {
		return nil, fmt.Errorf("%w: default agent is required", domain.ErrValidation)
	}
	r := &Registry{agents: make(map[string]CodingAgent), defaultName: defaultName}
	for _, agent := range configured {
		if agent == nil || strings.TrimSpace(agent.Name()) == "" {
			return nil, fmt.Errorf("%w: configured agent is invalid", domain.ErrValidation)
		}
		name := agent.Name()
		if _, exists := r.agents[name]; exists {
			return nil, fmt.Errorf("%w: duplicate agent %q", domain.ErrValidation, name)
		}
		r.agents[name] = agent
	}
	if _, ok := r.agents[defaultName]; !ok {
		return nil, fmt.Errorf("%w: default agent %q is unavailable", domain.ErrValidation, defaultName)
	}
	return r, nil
}

func (r *Registry) List() []CodingAgent {
	names := make([]string, 0, len(r.agents))
	for name := range r.agents {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]CodingAgent, 0, len(names))
	for _, name := range names {
		out = append(out, r.agents[name])
	}
	return out
}

func (r *Registry) Get(name string) (CodingAgent, error) {
	agent, ok := r.agents[name]
	if !ok {
		return nil, fmt.Errorf("%w: agent %q", domain.ErrUnknownAgent, name)
	}
	return agent, nil
}
func (r *Registry) Default() string { return r.defaultName }

func RequireReasoning(agent CodingAgent, effort domain.ReasoningEffort) error {
	if err := effort.Validate(); err != nil {
		return err
	}
	if !agent.Capabilities(context.Background()).ReasoningEffort {
		return fmt.Errorf("%w: agent %q does not support reasoning effort", domain.ErrUnsupportedCapability, agent.Name())
	}
	return nil
}
