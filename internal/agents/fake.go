package agents

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

type Call struct{ Operation, Prompt, ThreadID string }

type Fake struct {
	AgentName                             string
	Caps                                  Capabilities
	Response                              string
	StartError, ContinueError, ResetError error
	Delay                                 time.Duration
	mu                                    sync.Mutex
	calls                                 []Call
	nextThread                            int
}

func NewFake(name string, caps Capabilities) *Fake {
	return &Fake{AgentName: name, Caps: caps, Response: "fake response"}
}
func (f *Fake) Name() string                              { return f.AgentName }
func (f *Fake) Capabilities(context.Context) Capabilities { return f.Caps }
func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call(nil), f.calls...)
}
func (f *Fake) wait(ctx context.Context) error {
	if f.Delay <= 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}
	timer := time.NewTimer(f.Delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
func (f *Fake) Start(ctx context.Context, req StartRequest) (Response, error) {
	if err := f.wait(ctx); err != nil {
		return Response{}, err
	}
	if f.StartError != nil {
		return Response{}, f.StartError
	}
	f.mu.Lock()
	f.nextThread++
	id := fmt.Sprintf("%s-thread-%d", f.AgentName, f.nextThread)
	f.calls = append(f.calls, Call{"start", req.Prompt, id})
	f.mu.Unlock()
	return Response{Text: f.Response, BackendThreadID: id, Metadata: map[string]string{"fake": "true"}}, nil
}
func (f *Fake) Continue(ctx context.Context, req ContinueRequest) (Response, error) {
	if err := f.wait(ctx); err != nil {
		return Response{}, err
	}
	if f.ContinueError != nil {
		return Response{}, f.ContinueError
	}
	if req.BackendThreadID == "" {
		return Response{}, errors.New("backend thread ID is required")
	}
	f.mu.Lock()
	f.calls = append(f.calls, Call{"continue", req.Prompt, req.BackendThreadID})
	f.mu.Unlock()
	return Response{Text: f.Response, BackendThreadID: req.BackendThreadID, Metadata: map[string]string{"fake": "true"}}, nil
}
func (f *Fake) Reset(ctx context.Context, req ResetRequest) error {
	if err := f.wait(ctx); err != nil {
		return err
	}
	if f.ResetError != nil {
		return f.ResetError
	}
	f.mu.Lock()
	f.calls = append(f.calls, Call{"reset", "", req.BackendThreadID})
	f.mu.Unlock()
	return nil
}
