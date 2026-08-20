// Package codex runs the locally installed Codex CLI.
package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/codex-remote-exec/codex-remote-exec/internal/agents"
	"github.com/codex-remote-exec/codex-remote-exec/internal/domain"
)

const (
	defaultTurnTimeout = 10 * time.Minute
	defaultOutputLimit = 1 << 20
	defaultStderrLimit = 16 << 10
	localAgentName     = "codex"
	localCodexCommand  = "codex"
)

// Options keeps process execution testable. Production uses NewLocal, which
// resolves "codex" from PATH and inherits the service environment normally.
type Options struct {
	Name, Command                  string
	ArgsPrefix                     []string
	TurnTimeout                    time.Duration
	MaxOutputBytes, MaxStderrBytes int
	Env                            []string
}

type Adapter struct{ options Options }

func NewLocal() (*Adapter, error) {
	return NewWithOptions(Options{Name: localAgentName, Command: localCodexCommand})
}

func NewWithOptions(opts Options) (*Adapter, error) {
	if strings.TrimSpace(opts.Name) == "" || strings.TrimSpace(opts.Command) == "" {
		return nil, fmt.Errorf("%w: Codex name and command are required", domain.ErrValidation)
	}
	if _, err := exec.LookPath(opts.Command); err != nil {
		return nil, fmt.Errorf("%w: local Codex executable %q is unavailable", domain.ErrValidation, opts.Command)
	}
	if opts.TurnTimeout <= 0 {
		opts.TurnTimeout = defaultTurnTimeout
	}
	if opts.MaxOutputBytes <= 0 {
		opts.MaxOutputBytes = defaultOutputLimit
	}
	if opts.MaxStderrBytes <= 0 {
		opts.MaxStderrBytes = defaultStderrLimit
	}
	return &Adapter{options: opts}, nil
}

func (a *Adapter) Name() string { return a.options.Name }

func (a *Adapter) Capabilities(context.Context) agents.Capabilities {
	return agents.Capabilities{PersistentThreads: true, ReasoningEffort: true, StructuredOutput: true}
}

func (a *Adapter) Start(ctx context.Context, req agents.StartRequest) (agents.Response, error) {
	if err := req.ReasoningEffort.Validate(); err != nil {
		return agents.Response{}, err
	}
	args := []string{
		"exec", "--json", "--sandbox", "workspace-write", "--cd", req.WorkingDir,
		"-c", reasoningConfig(req.ReasoningEffort), "-",
	}
	return a.run(ctx, req.WorkingDir, req.Prompt, args, "")
}

func (a *Adapter) Continue(ctx context.Context, req agents.ContinueRequest) (agents.Response, error) {
	if req.BackendThreadID == "" {
		return agents.Response{}, fmt.Errorf("%w: Codex session ID is required", domain.ErrValidation)
	}
	if err := req.ReasoningEffort.Validate(); err != nil {
		return agents.Response{}, err
	}
	args := []string{
		"exec", "resume", "--json", "-c", reasoningConfig(req.ReasoningEffort),
		req.BackendThreadID, "-",
	}
	return a.run(ctx, req.WorkingDir, req.Prompt, args, req.BackendThreadID)
}

// Reset abandons the orchestration chat. Codex sessions are local CLI state;
// there is no extra remote resource to delete or archive.
func (a *Adapter) Reset(context.Context, agents.ResetRequest) error { return nil }

func reasoningConfig(effort domain.ReasoningEffort) string {
	return fmt.Sprintf("model_reasoning_effort=%q", effort)
}

func (a *Adapter) run(parent context.Context, workingDir, prompt string, args []string, knownSessionID string) (agents.Response, error) {
	ctx, cancel := context.WithTimeout(parent, a.options.TurnTimeout)
	defer cancel()

	fullArgs := append(append([]string{}, a.options.ArgsPrefix...), args...)
	cmd := exec.CommandContext(ctx, a.options.Command, fullArgs...)
	cmd.Dir = workingDir
	cmd.Stdin = strings.NewReader(prompt)
	if a.options.Env != nil {
		cmd.Env = a.options.Env
	}
	stdout := &boundedBuffer{limit: a.options.MaxOutputBytes}
	stderr := &boundedBuffer{limit: a.options.MaxStderrBytes}
	cmd.Stdout, cmd.Stderr = stdout, stderr

	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return agents.Response{}, fmt.Errorf("Codex execution timed out: %w", ctx.Err())
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return agents.Response{}, context.Canceled
	}
	if err != nil {
		return agents.Response{}, fmt.Errorf("Codex execution failed: %w; stderr: %s", err, redact(stderr.String()))
	}
	if stdout.truncated {
		return agents.Response{}, errors.New("Codex event output exceeded limit")
	}

	sessionID, text, err := parseJSONL(stdout.String())
	if err != nil {
		return agents.Response{}, err
	}
	if sessionID == "" {
		sessionID = knownSessionID
	}
	if sessionID == "" {
		return agents.Response{}, errors.New("Codex returned no session ID")
	}
	if text == "" {
		return agents.Response{}, errors.New("Codex returned no assistant response")
	}
	return agents.Response{
		Text: text, BackendThreadID: sessionID,
		Metadata: map[string]string{"protocol": "codex-exec-jsonl"},
	}, nil
}

func parseJSONL(value string) (sessionID, finalText string, err error) {
	for _, line := range strings.Split(value, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var event map[string]any
		if decodeErr := json.Unmarshal([]byte(line), &event); decodeErr != nil {
			continue
		}
		if id, _ := event["thread_id"].(string); id != "" {
			sessionID = id
		}
		if thread, _ := event["thread"].(map[string]any); thread != nil {
			if id, _ := thread["id"].(string); id != "" {
				sessionID = id
			}
		}
		if text := assistantText(event); text != "" {
			finalText = text
		}
	}
	return sessionID, strings.TrimSpace(finalText), nil
}

func assistantText(event map[string]any) string {
	if item, _ := event["item"].(map[string]any); item != nil {
		itemType, _ := item["type"].(string)
		role, _ := item["role"].(string)
		if role == "assistant" || strings.Contains(itemType, "agent_message") || strings.Contains(itemType, "assistant_message") {
			if text := textValue(item); text != "" {
				return text
			}
		}
	}
	eventType, _ := event["type"].(string)
	role, _ := event["role"].(string)
	if role == "assistant" || strings.Contains(eventType, "agent_message") || strings.Contains(eventType, "assistant_message") {
		return textValue(event)
	}
	for _, key := range []string{"final_response", "last_message", "response"} {
		if text := flattenText(event[key]); text != "" {
			return text
		}
	}
	return ""
}

func textValue(value map[string]any) string {
	for _, key := range []string{"text", "message", "content", "output_text"} {
		if text := flattenText(value[key]); text != "" {
			return text
		}
	}
	return ""
}

func flattenText(value any) string {
	switch value := value.(type) {
	case string:
		return value
	case []any:
		var out strings.Builder
		for _, item := range value {
			out.WriteString(flattenText(item))
		}
		return strings.TrimSpace(out.String())
	case map[string]any:
		return textValue(value)
	default:
		return ""
	}
}

type boundedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - b.buf.Len()
	if remaining <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		_, _ = b.buf.Write(p[:remaining])
		b.truncated = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *boundedBuffer) String() string { return b.buf.String() }

func redact(value string) string {
	value = strings.TrimSpace(value)
	value = bearerPattern.ReplaceAllString(value, "$1<redacted>")
	value = secretParamPattern.ReplaceAllString(value, "$1=<redacted>")
	value = credentialURLPattern.ReplaceAllString(value, "://<redacted>@")
	if len(value) > 1024 {
		value = value[:1024] + "…"
	}
	return value
}

var (
	bearerPattern        = regexp.MustCompile(`(?i)(bearer\s+)[^\s]+`)
	secretParamPattern   = regexp.MustCompile(`(?i)(token|api[_-]?key|password)=([^\s&]+)`)
	credentialURLPattern = regexp.MustCompile(`://[^/@\s]+:[^/@\s]+@`)
)

var _ agents.CodingAgent = (*Adapter)(nil)
