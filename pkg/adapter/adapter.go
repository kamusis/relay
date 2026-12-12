package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// AgentType identifies the AI coding assistant platform.
type AgentType string

const (
	// AgentAntigravity represents Google Antigravity.
	AgentAntigravity AgentType = "antigravity"
	// AgentQoder represents Qoder / QoderWork.
	AgentQoder AgentType = "qoder"
	// AgentCodex represents OpenAI Codex.
	AgentCodex AgentType = "codex"
	// AgentClaude represents Anthropic Claude Code.
	AgentClaude AgentType = "claude"
	// AgentPi represents Pi Coding Agent (pi-agent / pi-acp).
	AgentPi AgentType = "pi"
	// AgentZed represents Zed's native AI Agent Panel.
	AgentZed AgentType = "zed"
	// AgentCLI represents a direct CLI / shell caller (linkless relay ask).
	AgentCLI AgentType = "cli"
)

const (
	// WorkspaceAll represents listing sessions across all workspaces without filtering.
	WorkspaceAll = ""
	// WorkspaceNone represents listing strictly sessions with no associated workspace.
	WorkspaceNone = ":none:"
)

// ParseAgentType normalizes user-provided agent strings (including shorthands) into canonical AgentType.
func ParseAgentType(s string) (AgentType, error) {
	norm := strings.ToLower(strings.TrimSpace(s))
	switch norm {
	case "antigravity", "agy":
		return AgentAntigravity, nil
	case "qoder", "qoderwork", "qw":
		return AgentQoder, nil
	case "codex":
		return AgentCodex, nil
	case "claude", "claudecode":
		return AgentClaude, nil
	case "pi", "pi-agent", "pi-coding-agent":
		return AgentPi, nil
	case "zed", "zed-agent":
		return AgentZed, nil
	default:
		return AgentType(norm), fmt.Errorf("unknown agent type: %s", s)
	}
}

// Session represents an active or historical agent conversation context.
// It serves as both the live query result and the cached endpoint stored in links.json.
type Session struct {
	ID        string    `json:"id"`
	Agent     AgentType `json:"agent"`
	Title     string    `json:"title"`     // Human-readable title (cached for list display)
	Workspace string    `json:"workspace"` // Associated workspace path (cached for list display)
	UpdatedAt int64     `json:"updated_at"`
}

// Link represents an explicit named communication channel between two agent sessions.
type Link struct {
	Name      string  `json:"name"`      // Unique link name, e.g. "moc-qoder", "hotfix"
	SessionA  Session `json:"session_a"` // Endpoint A
	SessionB  Session `json:"session_b"` // Endpoint B
	CreatedAt int64   `json:"created_at"`
	UpdatedAt int64   `json:"updated_at"`
}

// resolveEndpoint matches an identifier (agent type or session ID prefix) against SessionA/SessionB
// and returns isolated copies of the matched session and its counterpart.
func (l *Link) resolveEndpoint(ident, role string) (matched, other *Session, err error) {
	trimmed := strings.TrimSpace(ident)
	targetAgent, parseErr := ParseAgentType(trimmed)

	var matchA, matchB bool
	if parseErr == nil {
		if l.SessionA.Agent == targetAgent {
			matchA = true
		}
		if l.SessionB.Agent == targetAgent {
			matchB = true
		}
	}

	// Match by Session ID exact or prefix
	if !matchA && !matchB {
		if strings.HasPrefix(l.SessionA.ID, trimmed) {
			matchA = true
		}
		if strings.HasPrefix(l.SessionB.ID, trimmed) {
			matchB = true
		}
	}

	if matchA && matchB {
		return nil, nil, fmt.Errorf("%s '%s' is ambiguous in link '%s': both endpoints match (use full session ID to disambiguate)", role, ident, l.Name)
	}
	if !matchA && !matchB {
		return nil, nil, fmt.Errorf("%s '%s' does not match any endpoint in link '%s' (%s:%s, %s:%s)",
			role, ident, l.Name, l.SessionA.Agent, ShortID(l.SessionA.ID), l.SessionB.Agent, ShortID(l.SessionB.ID))
	}

	if matchA {
		sessA := l.SessionA
		sessB := l.SessionB
		return &sessA, &sessB, nil
	}
	sessB := l.SessionB
	sessA := l.SessionA
	return &sessB, &sessA, nil
}

// ResolveEndpoints determines the source and target sessions given a user-specified target identifier.
// The target identifier can be an AgentType (e.g. "agy", "qoder", "pi") or a Session ID / prefix.
func (l *Link) ResolveEndpoints(targetIdent string) (source, target *Session, err error) {
	tgt, src, err := l.resolveEndpoint(targetIdent, "target")
	if err != nil {
		return nil, nil, err
	}
	return src, tgt, nil
}

// ResolveSource determines the source and target sessions given a user-specified source identifier.
// The source identifier can be an AgentType (e.g. "qoder", "agy", "pi") or a Session ID / prefix.
func (l *Link) ResolveSource(sourceIdent string) (source, target *Session, err error) {
	return l.resolveEndpoint(sourceIdent, "source")
}

// TransmissionStatus represents the delivery outcome of a transmission.
type TransmissionStatus string

const (
	TransmissionDelivered TransmissionStatus = "delivered"
	TransmissionFailed    TransmissionStatus = "failed"
)

// Transmission represents an audited historical record of a cross-agent relay.
type Transmission struct {
	ID          string             `json:"id"`                    // Unique transmission event UUID
	LinkName    string             `json:"link_name"`             // Link channel name (e.g. "moc-qoder")
	FromAgent   AgentType          `json:"from_agent"`            // Sender agent (e.g. "qoder")
	FromSession string             `json:"from_session"`          // Sender session ID
	ToAgent     AgentType          `json:"to_agent"`              // Recipient agent (e.g. "antigravity")
	ToSession   string             `json:"to_session"`            // Recipient session ID
	UserPrompt  string             `json:"user_prompt,omitempty"` // User-supplied directive (e.g. "按方案 a 修复")
	Body        string             `json:"body"`                  // Extracted markdown output from source agent
	Timestamp   int64              `json:"timestamp"`             // Event Unix timestamp
	Status      TransmissionStatus `json:"status,omitempty"`      // Delivery outcome: "delivered" or "failed"
	Error       string             `json:"error,omitempty"`       // Delivery error description if failed
}

// FormatPayload formats the transmission into a structured message envelope for the target agent.
func (t *Transmission) FormatPayload() string {
	fromShort := ShortID(t.FromSession)
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("[Relay from %s (session: %s) via link '%s']\n\n", t.FromAgent, fromShort, t.LinkName))
	if strings.TrimSpace(t.UserPrompt) != "" {
		sb.WriteString(fmt.Sprintf("User Directive: %s\n\n", strings.TrimSpace(t.UserPrompt)))
	}
	sb.WriteString("---\n")
	sb.WriteString(strings.TrimSpace(t.Body))
	return sb.String()
}

// ShortID returns the first 8 characters of an ID for compact human-readable display.
func ShortID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8]
}

// Adapter defines the contract every AI agent driver must implement.
type Adapter interface {
	// Type returns the unique identifier for this agent type.
	Type() AgentType

	// GetSession verifies session existence and returns fresh metadata.
	// Returns ErrSessionNotFound if deleted.
	GetSession(sessionID string) (*Session, error)

	// GetLatestAssistantOutput extracts the latest completed assistant turn.
	// Returns ErrTurnInProgress if the agent is still generating.
	// Returns ErrNoOutputFound if no assistant message exists.
	GetLatestAssistantOutput(sessionID string) (string, error)

	// Deliver formats and injects the transmission into the target session.
	Deliver(ctx context.Context, t Transmission) error

	// ListSessions discovers sessions available locally, optionally filtered by workspace.
	ListSessions(workspace string, limit int) ([]Session, error)
}

// AskRequest describes a direct linkless request sent to a headless-capable target agent.
type AskRequest struct {
	SessionID string // Optional existing session ID (exact or prefix) to resume; empty creates a new session
	Workspace string // Working directory for the target agent
	Model     string // Optional explicit model override passed to the target CLI (e.g. "vllm/qwen3.8-27b-fp8")
	Prompt    string // Fully rendered prompt text
}

// AskResponse captures the synchronous result of a direct linkless Ask call.
type AskResponse struct {
	SessionID string // Resulting target session ID (for multi-round follow-up)
	Output    string // Final assistant reply text
}

// Asker is optionally implemented by adapters that support direct, linkless headless execution
// (returning the target session ID and final reply synchronously without a pre-existing Link).
type Asker interface {
	Ask(ctx context.Context, req AskRequest) (*AskResponse, error)
}

// ActivityMonitor is optionally implemented by adapters that can report live session
// progress on disk (such as transcript JSONL growth or subagent writes) while a
// headless turn is executing.
type ActivityMonitor interface {
	// ActivitySignature returns a deterministic fingerprint representing the current
	// on-disk state of the target session's transcript and sidecar files.
	// When sessionID is non-empty, monitors that specific session; when empty (new
	// session), monitors session files belonging to workspace.
	// Returning an empty signature with a nil error is valid when no files exist yet.
	ActivitySignature(sessionID, workspace string) (string, error)
}

// SessionAvailabilityChecker is optionally implemented by adapters that can detect
// whether a session is currently held open by an interactive TUI/GUI process
// (for example, via an OS flock on a presence lock file), so linkless `relay ask`
// auto-reuse skips busy interactive sessions instead of colliding with them.
type SessionAvailabilityChecker interface {
	IsSessionActiveElsewhere(sessionID string) bool
}

// ParseCLIResultJSON extracts session_id, result text, and is_error from the JSON result envelope
// emitted by Claude Code (`--output-format json`) and Qoder CLI (`-f json`).
func ParseCLIResultJSON(raw []byte) (sessionID, result string, isError bool, ok bool) {
	type cliResult struct {
		Type      string `json:"type"`
		SessionID string `json:"session_id"`
		Result    string `json:"result"`
		IsError   bool   `json:"is_error"`
	}

	// Scan from the last JSON line upward in case diagnostic text preceded the JSON object.
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var env cliResult
		if err := json.Unmarshal([]byte(line), &env); err == nil && (env.Type == "result" || env.SessionID != "" || env.Result != "") {
			return strings.TrimSpace(env.SessionID), strings.TrimSpace(env.Result), env.IsError, true
		}
	}

	// Fallback: try parsing the entire payload as a pretty-printed single JSON object.
	var full cliResult
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(raw))), &full); err == nil && (full.Type == "result" || full.SessionID != "" || full.Result != "") {
		return strings.TrimSpace(full.SessionID), strings.TrimSpace(full.Result), full.IsError, true
	}
	return "", "", false, false
}
