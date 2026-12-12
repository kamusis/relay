package antigravity

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kamusis/relay/pkg/adapter"
	_ "modernc.org/sqlite"
)

// Config configures the Antigravity adapter paths.
type Config struct {
	BaseDir  string   // Single explicit data dir; overrides default discovery when set
	BaseDirs []string // Optional explicit list of data dirs; overrides BaseDir and defaults when non-empty
	CLIPath  string   // Optional explicit path to the agy CLI binary
}

// Adapter implements adapter.Adapter, adapter.Asker, and adapter.ActivityMonitor for Google Antigravity
// (both IDE and Antigravity CLI `agy`).
type Adapter struct {
	baseDirs     []string
	cliPath      string
	discoverLSFn func() (string, string, error)
}

// New creates a new Antigravity Adapter with default or custom config.
func New(cfg ...Config) *Adapter {
	var c Config
	if len(cfg) > 0 {
		c = cfg[0]
	}

	var explicitDirs []string
	if len(c.BaseDirs) > 0 {
		for _, d := range c.BaseDirs {
			if trimmed := strings.TrimSpace(d); trimmed != "" {
				explicitDirs = append(explicitDirs, trimmed)
			}
		}
	} else if trimmed := strings.TrimSpace(c.BaseDir); trimmed != "" {
		explicitDirs = []string{trimmed}
	}

	return &Adapter{
		baseDirs:     explicitDirs,
		cliPath:      strings.TrimSpace(c.CLIPath),
		discoverLSFn: discoverLS,
	}
}

// Type returns the unique identifier for Antigravity.
func (a *Adapter) Type() adapter.AgentType {
	return adapter.AgentAntigravity
}

// dataDirs returns the ordered, symlink-deduplicated Antigravity data directories to inspect.
// Precedence: explicit Config.BaseDirs/BaseDir > ANTIGRAVITY_BASE_DIR env > default IDE + CLI paths.
func (a *Adapter) dataDirs() []string {
	if len(a.baseDirs) > 0 {
		return dedupeDirs(a.baseDirs)
	}
	if envRaw := strings.TrimSpace(os.Getenv("ANTIGRAVITY_BASE_DIR")); envRaw != "" {
		var dirs []string
		for _, part := range filepath.SplitList(envRaw) {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				dirs = append(dirs, trimmed)
			}
		}
		if len(dirs) > 0 {
			return dedupeDirs(dirs)
		}
	}
	home, _ := os.UserHomeDir()
	return dedupeDirs([]string{
		filepath.Join(home, ".gemini", "antigravity"),
		filepath.Join(home, ".gemini", "antigravity-cli"),
	})
}

// dedupeDirs removes duplicate directories after resolving symlinks (e.g. when
// ~/.gemini/antigravity is symlinked to ~/.gemini/antigravity-cli), preserving
// the canonical path so CLI-vs-IDE directory detection remains accurate.
func dedupeDirs(dirs []string) []string {
	seen := make(map[string]struct{}, len(dirs))
	out := make([]string, 0, len(dirs))
	for _, raw := range dirs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		canonical := filepath.Clean(trimmed)
		if resolved, err := filepath.EvalSymlinks(trimmed); err == nil && resolved != "" {
			canonical = filepath.Clean(resolved)
		}
		if _, exists := seen[canonical]; exists {
			continue
		}
		seen[canonical] = struct{}{}
		out = append(out, canonical)
	}
	return out
}

func isCLIBaseDir(baseDir string) bool {
	if strings.TrimSpace(baseDir) == "" {
		return false
	}
	canonical := filepath.Clean(baseDir)
	if resolved, err := filepath.EvalSymlinks(baseDir); err == nil && resolved != "" {
		canonical = filepath.Clean(resolved)
	}
	return filepath.Base(canonical) == "antigravity-cli"
}

func dbPathIn(baseDir string) string {
	return filepath.Join(baseDir, "conversation_summaries.db")
}

func agentAPIPathIn(baseDir string) string {
	return filepath.Join(baseDir, "bin", "agentapi")
}

func transcriptPathIn(baseDir, sessionID string) string {
	return filepath.Join(baseDir, "brain", sessionID, ".system_generated", "logs", "transcript.jsonl")
}

func transcriptFullPathIn(baseDir, sessionID string) string {
	return filepath.Join(baseDir, "brain", sessionID, ".system_generated", "logs", "transcript_full.jsonl")
}

func presenceLockPathIn(baseDir, sessionID string) string {
	return filepath.Join(baseDir, "presence", sessionID+".lock")
}

// IsSessionActiveElsewhere implements adapter.SessionAvailabilityChecker by probing
// whether another live `agy` process holds an exclusive flock on presence/<id>.lock.
func (a *Adapter) IsSessionActiveElsewhere(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return false
	}
	sess, baseDir, _, err := a.resolveSession(sid)
	if err != nil {
		return false
	}
	return probePresenceLocked(presenceLockPathIn(baseDir, sess.ID))
}

// openDBIn opens the SQLite conversation summaries database in baseDir in read-only mode.
func openDBIn(baseDir string) (*sql.DB, error) {
	path := dbPathIn(baseDir)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil, fmt.Errorf("antigravity database not found at %s: %w", path, adapter.ErrSessionNotFound)
	}

	dsn := fmt.Sprintf("file:%s?mode=ro", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open antigravity database: %w", err)
	}
	return db, nil
}

// FindCLI locates the Antigravity CLI (`agy`) binary on the host.
func (a *Adapter) FindCLI() (string, error) {
	if a.cliPath != "" {
		if _, err := os.Stat(a.cliPath); err == nil {
			return a.cliPath, nil
		}
		return "", fmt.Errorf("configured agy CLI binary not found at %s", a.cliPath)
	}

	if custom := strings.TrimSpace(os.Getenv("AGY_CLI_PATH")); custom != "" {
		if _, err := os.Stat(custom); err == nil {
			return custom, nil
		}
		if p, err := exec.LookPath(custom); err == nil {
			return p, nil
		}
		return "", fmt.Errorf("AGY_CLI_PATH binary not found at %s", custom)
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidate := filepath.Join(home, ".local", "bin", "agy")
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}

	if p, err := exec.LookPath("agy"); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("agy CLI binary not found in PATH or ~/.local/bin/agy")
}

// sanitizedCLIEnv builds the child environment for headless `agy -p` execution.
// It strips SSH session markers (which cause agy to treat itself as signed out
// and block waiting for interactive OAuth) as well as parent Antigravity session
// variables (so an isolated headless turn does not inherit unrelated LS tokens).
func sanitizedCLIEnv() []string {
	strip := map[string]bool{
		"SSH_CONNECTION":              true,
		"SSH_CLIENT":                  true,
		"SSH_TTY":                     true,
		"ANTIGRAVITY_LS_ADDRESS":      true,
		"ANTIGRAVITY_CSRF_TOKEN":      true,
		"ANTIGRAVITY_CONVERSATION_ID": true,
		"ANTIGRAVITY_PROJECT_ID":      true,
	}
	src := os.Environ()
	out := make([]string, 0, len(src))
	for _, entry := range src {
		if k, _, ok := strings.Cut(entry, "="); ok && strip[k] {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// parseWorkspaceURI converts a JSON workspace_uris array into a clean local directory path.
func parseWorkspaceURI(raw string) string {
	if raw == "" {
		return ""
	}
	var uris []string
	if err := json.Unmarshal([]byte(raw), &uris); err == nil && len(uris) > 0 {
		clean := strings.TrimPrefix(uris[0], "file://")
		return filepath.Clean(clean)
	}
	// Fallback if not JSON array
	clean := strings.TrimPrefix(raw, "file://")
	return filepath.Clean(clean)
}

// parseTime parses SQLite datetime strings into unix timestamps.
func parseTime(raw string) int64 {
	layouts := []string{
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999Z07:00",
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, raw); err == nil {
			return t.Unix()
		}
	}
	return 0
}

type sessionMatch struct {
	id           string
	title        string
	wsRaw        string
	updatedAt    int64
	notFullyIdle int
	killed       int
	baseDir      string
}

// resolveSession searches all configured Antigravity data directories for a session
// by exact ID or unique prefix, returning the session metadata, owning base directory,
// and not_fully_idle status.
func (a *Adapter) resolveSession(sessionID string) (*adapter.Session, string, int, error) {
	dirs := a.dataDirs()
	if len(dirs) == 0 {
		return nil, "", 0, fmt.Errorf("antigravity database not found: %w", adapter.ErrSessionNotFound)
	}

	const query = `
		SELECT conversation_id, title, workspace_uris, last_modified_time, not_fully_idle, killed
		FROM conversation_summaries
		WHERE conversation_id = ? OR conversation_id LIKE ?;
	`

	var (
		foundAnyDB bool
		allMatches []sessionMatch
	)

	for _, dir := range dirs {
		if _, err := os.Stat(dbPathIn(dir)); os.IsNotExist(err) {
			continue
		}
		foundAnyDB = true

		db, err := openDBIn(dir)
		if err != nil {
			return nil, "", 0, err
		}

		rows, err := db.Query(query, sessionID, sessionID+"%")
		if err != nil {
			db.Close()
			return nil, "", 0, fmt.Errorf("failed to query antigravity session: %w", err)
		}

		for rows.Next() {
			var (
				r          sessionMatch
				lastModRaw string
			)
			if err := rows.Scan(&r.id, &r.title, &r.wsRaw, &lastModRaw, &r.notFullyIdle, &r.killed); err != nil {
				rows.Close()
				db.Close()
				return nil, "", 0, fmt.Errorf("failed to scan session row: %w", err)
			}
			r.updatedAt = parseTime(lastModRaw)
			r.baseDir = dir
			allMatches = append(allMatches, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			db.Close()
			return nil, "", 0, fmt.Errorf("error reading session rows: %w", err)
		}
		rows.Close()
		db.Close()
	}

	if !foundAnyDB {
		return nil, "", 0, fmt.Errorf("antigravity database not found in %s: %w", strings.Join(dirs, ", "), adapter.ErrSessionNotFound)
	}

	if len(allMatches) == 0 {
		return nil, "", 0, fmt.Errorf("%w: %s", adapter.ErrSessionNotFound, sessionID)
	}

	// 1. Exact match check: prefer active over killed, and latest UpdatedAt if duplicated across roots
	var (
		bestExactActive *sessionMatch
		sawExactKilled  bool
	)
	for i := range allMatches {
		r := &allMatches[i]
		if r.id != sessionID {
			continue
		}
		if r.killed != 0 {
			sawExactKilled = true
			continue
		}
		if bestExactActive == nil || r.updatedAt > bestExactActive.updatedAt {
			bestExactActive = r
		}
	}
	if bestExactActive != nil {
		return &adapter.Session{
			ID:        bestExactActive.id,
			Agent:     adapter.AgentAntigravity,
			Title:     bestExactActive.title,
			Workspace: parseWorkspaceURI(bestExactActive.wsRaw),
			UpdatedAt: bestExactActive.updatedAt,
		}, bestExactActive.baseDir, bestExactActive.notFullyIdle, nil
	}
	if sawExactKilled {
		return nil, "", 0, fmt.Errorf("%w: session %s was terminated/killed", adapter.ErrSessionNotFound, sessionID)
	}

	// 2. Prefix match: filter to active (killed == 0) and deduplicate by session ID
	activeByID := make(map[string]sessionMatch)
	for _, r := range allMatches {
		if r.killed != 0 {
			continue
		}
		if existing, ok := activeByID[r.id]; !ok || r.updatedAt > existing.updatedAt {
			activeByID[r.id] = r
		}
	}

	if len(activeByID) == 0 {
		return nil, "", 0, fmt.Errorf("%w: session matching prefix '%s' was terminated/killed", adapter.ErrSessionNotFound, sessionID)
	}

	if len(activeByID) > 1 {
		matchedIDs := make([]string, 0, len(activeByID))
		for id := range activeByID {
			matchedIDs = append(matchedIDs, adapter.ShortID(id))
		}
		sort.Strings(matchedIDs)
		return nil, "", 0, fmt.Errorf("%w: short ID prefix '%s' matches %d antigravity sessions: %s",
			adapter.ErrAmbiguousSession, sessionID, len(activeByID), strings.Join(matchedIDs, ", "))
	}

	for _, match := range activeByID {
		return &adapter.Session{
			ID:        match.id,
			Agent:     adapter.AgentAntigravity,
			Title:     match.title,
			Workspace: parseWorkspaceURI(match.wsRaw),
			UpdatedAt: match.updatedAt,
		}, match.baseDir, match.notFullyIdle, nil
	}

	return nil, "", 0, fmt.Errorf("%w: %s", adapter.ErrSessionNotFound, sessionID)
}

// GetSession queries the SQLite summaries table to confirm existence and fetch fresh metadata.
func (a *Adapter) GetSession(sessionID string) (*adapter.Session, error) {
	sess, _, _, err := a.resolveSession(sessionID)
	return sess, err
}

// transcriptRecord mirrors relevant fields from Antigravity's transcript.jsonl.
type transcriptRecord struct {
	StepIndex       int      `json:"step_index"`
	Source          string   `json:"source"`
	Type            string   `json:"type"`
	Status          string   `json:"status"`
	Content         string   `json:"content"`
	TruncatedFields []string `json:"truncated_fields"`
}

// GetLatestAssistantOutput extracts the latest assistant turn from transcript.jsonl.
func (a *Adapter) GetLatestAssistantOutput(sessionID string) (string, error) {
	sess, baseDir, notFullyIdle, err := a.resolveSession(sessionID)
	if err != nil {
		return "", err
	}

	// Verify idle status in DB, unless this is a self-invocation from within the active session.
	currentConvID := os.Getenv("ANTIGRAVITY_CONVERSATION_ID")
	isSelfInvocation := currentConvID != "" && (currentConvID == sess.ID || strings.HasPrefix(sess.ID, currentConvID) || strings.HasPrefix(currentConvID, sess.ID))

	if !isSelfInvocation && notFullyIdle == 1 {
		return "", adapter.ErrTurnInProgress
	}

	path := transcriptPathIn(baseDir, sess.ID)
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return "", fmt.Errorf("%w: transcript log not found at %s", adapter.ErrNoOutputFound, path)
	}
	if err != nil {
		return "", fmt.Errorf("failed to open transcript file: %w", err)
	}
	defer f.Close()

	var records []transcriptRecord
	scanner := bufio.NewScanner(f)
	buf := make([]byte, 64*1024)
	scanner.Buffer(buf, 16*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var r transcriptRecord
		if err := json.Unmarshal([]byte(line), &r); err == nil {
			records = append(records, r)
		}
	}

	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("failed to read transcript file: %w", err)
	}

	// Scan backwards for the latest assistant planner response with content
	for i := len(records) - 1; i >= 0; i-- {
		r := records[i]
		if r.Source == "MODEL" && r.Type == "PLANNER_RESPONSE" {
			// Check if content was truncated to transcript_full.jsonl
			isTruncated := false
			for _, tf := range r.TruncatedFields {
				if tf == "content" {
					isTruncated = true
					break
				}
			}

			if isTruncated {
				fullContent, err := readFullContentIn(baseDir, sess.ID, r.StepIndex)
				if err == nil && fullContent != "" {
					return fullContent, nil
				}
			}

			if strings.TrimSpace(r.Content) != "" {
				return strings.TrimSpace(r.Content), nil
			}
		}
	}

	return "", fmt.Errorf("%w for session %s", adapter.ErrNoOutputFound, sess.ID)
}

// readFullContentIn reads the complete untruncated content from transcript_full.jsonl for a step.
func readFullContentIn(baseDir, sessionID string, stepIndex int) (string, error) {
	fullPath := transcriptFullPathIn(baseDir, sessionID)
	f, err := os.Open(fullPath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	buf := make([]byte, 64*1024)
	scanner.Buffer(buf, 32*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var r transcriptRecord
		if err := json.Unmarshal([]byte(line), &r); err == nil {
			if r.StepIndex == stepIndex && strings.TrimSpace(r.Content) != "" {
				return strings.TrimSpace(r.Content), nil
			}
		}
	}
	return "", fmt.Errorf("step %d not found in full transcript", stepIndex)
}

func (a *Adapter) findAgentAPI(preferredBaseDir string) (string, error) {
	if preferredBaseDir != "" {
		bin := agentAPIPathIn(preferredBaseDir)
		if _, err := os.Stat(bin); err == nil {
			return bin, nil
		}
	}
	var checked []string
	for _, dir := range a.dataDirs() {
		bin := agentAPIPathIn(dir)
		checked = append(checked, bin)
		if _, err := os.Stat(bin); err == nil {
			return bin, nil
		}
	}
	if len(checked) == 0 {
		return "", fmt.Errorf("antigravity agentapi binary not found")
	}
	return "", fmt.Errorf("antigravity agentapi binary not found at %s", strings.Join(checked, ", "))
}

func (a *Adapter) deliverViaAgentAPI(ctx context.Context, baseDir, addr, token, toSession, payload string) error {
	bin, err := a.findAgentAPI(baseDir)
	if err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, bin, "send-message", toSession, payload)

	// Pass ANTIGRAVITY_LS_ADDRESS and ANTIGRAVITY_CSRF_TOKEN strictly via child environment
	srcEnv := os.Environ()
	env := make([]string, 0, len(srcEnv)+2)
	for _, entry := range srcEnv {
		if k, _, ok := strings.Cut(entry, "="); ok && (k == "ANTIGRAVITY_LS_ADDRESS" || k == "ANTIGRAVITY_CSRF_TOKEN") {
			continue
		}
		env = append(env, entry)
	}
	env = append(env, "ANTIGRAVITY_LS_ADDRESS="+addr)
	env = append(env, "ANTIGRAVITY_CSRF_TOKEN="+token)
	cmd.Env = env

	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("agentapi send-message failed: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

// parseAgyResultJSON parses JSON output from `agy --output-format json`.
// Expected schema: {"conversation_id":"...","status":"SUCCESS"|"ERROR","response":"...","error":"..."}
// Also falls back to adapter.ParseCLIResultJSON for compatibility.
func parseAgyResultJSON(raw []byte) (sessionID, output, errMsg string, isErr, ok bool) {
	type agyResult struct {
		ConversationID string `json:"conversation_id"`
		Status         string `json:"status"`
		Response       string `json:"response"`
		Error          string `json:"error"`
	}

	tryParse := func(b []byte) (string, string, string, bool, bool) {
		var r agyResult
		if err := json.Unmarshal(b, &r); err != nil {
			return "", "", "", false, false
		}
		if r.ConversationID == "" && r.Status == "" && r.Response == "" && r.Error == "" {
			return "", "", "", false, false
		}
		errFlag := strings.EqualFold(strings.TrimSpace(r.Status), "ERROR") || strings.TrimSpace(r.Error) != ""
		return strings.TrimSpace(r.ConversationID), strings.TrimSpace(r.Response), strings.TrimSpace(r.Error), errFlag, true
	}

	// Scan from the last JSON line upward in case diagnostic text preceded the JSON envelope.
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "{") {
			continue
		}
		if sid, out, em, ie, matched := tryParse([]byte(line)); matched {
			return sid, out, em, ie, true
		}
	}

	if sid, out, em, ie, matched := tryParse([]byte(strings.TrimSpace(string(raw)))); matched {
		return sid, out, em, ie, true
	}

	if sid, res, ie, matched := adapter.ParseCLIResultJSON(raw); matched {
		em := ""
		if ie {
			em = res
		}
		return sid, res, em, ie, true
	}

	return "", "", "", false, false
}

// Ask executes a direct headless Antigravity CLI (`agy -p`) turn and returns the
// conversation ID and final assistant response.
func (a *Adapter) Ask(ctx context.Context, req adapter.AskRequest) (*adapter.AskResponse, error) {
	cliPath, err := a.FindCLI()
	if err != nil {
		return nil, err
	}

	ws := strings.TrimSpace(req.Workspace)
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID != "" {
		sess, baseDir, _, err := a.resolveSession(sessionID)
		if err != nil {
			return nil, err
		}
		lockPath := presenceLockPathIn(baseDir, sess.ID)
		if probePresenceLocked(lockPath) {
			return nil, fmt.Errorf("antigravity session %s is currently open in an active agy TUI (%s is locked); use 'relay ask agy --new' to start a dedicated session instead of sharing a live TUI", adapter.ShortID(sess.ID), lockPath)
		}
		sessionID = sess.ID
		if ws == "" {
			ws = sess.Workspace
		}
	}
	if ws == "" {
		ws = "."
	} else if strings.TrimSpace(req.Workspace) == "" {
		if _, statErr := os.Stat(ws); statErr != nil {
			ws = "."
		}
	}

	args := []string{"--dangerously-skip-permissions", "--output-format", "json"}
	if model := strings.TrimSpace(req.Model); model != "" {
		args = append(args, "--model", model)
	}
	if sessionID != "" {
		args = append(args, "--conversation", sessionID)
	}
	args = append(args, "-p="+req.Prompt)

	cmd := exec.CommandContext(ctx, cliPath, args...)
	cmd.Dir = ws
	cmd.Env = sanitizedCLIEnv()

	out, err := cmd.CombinedOutput()
	parsedSID, result, errMsg, isErr, ok := parseAgyResultJSON(out)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("antigravity cli execution timed out (context deadline exceeded)")
		}
		detail := strings.TrimSpace(string(out))
		if ok && errMsg != "" {
			detail = errMsg
		}
		return nil, fmt.Errorf("antigravity cli ask failed: %s: %w", detail, err)
	}

	if parsedSID != "" {
		sessionID = parsedSID
	}
	if ok && isErr {
		if errMsg == "" {
			errMsg = result
		}
		return nil, fmt.Errorf("antigravity cli returned an error: %s", errMsg)
	}
	if result == "" && sessionID != "" {
		if fallback, fbErr := a.GetLatestAssistantOutput(sessionID); fbErr == nil {
			result = fallback
		}
	}
	if result == "" && !ok {
		result = strings.TrimSpace(string(out))
	}
	return &adapter.AskResponse{
		SessionID: sessionID,
		Output:    result,
	}, nil
}

// Deliver formats and injects the transmission into Antigravity.
//
// Routing order (fail-closed):
//  1. Explicit ANTIGRAVITY_LS_ADDRESS + ANTIGRAVITY_CSRF_TOKEN pair -> agentapi send-message
//     (a partial pair always fails closed).
//  2. Target session resides in an Antigravity CLI data dir (~/.gemini/antigravity-cli) ->
//     headless `agy -p --conversation <id>`.
//  3. Otherwise (IDE data dir) -> auto-discover IDE language_server and call agentapi send-message;
//     falls back to headless `agy` only if an explicit CLIPath/AGY_CLI_PATH override was configured.
func (a *Adapter) Deliver(ctx context.Context, t adapter.Transmission) error {
	payload := t.FormatPayload()

	// 1. Explicit LS environment variables take precedence and must be paired.
	addr, token, hasExplicitEnv, envErr := explicitLSEnv()
	if envErr != nil {
		return fmt.Errorf("cannot connect to antigravity: %w", envErr)
	}

	// Best-effort resolve target session to determine full ID, workspace, and owning data dir.
	targetID := strings.TrimSpace(t.ToSession)
	var (
		baseDir   string
		workspace string
	)
	if sess, dir, _, err := a.resolveSession(targetID); err == nil {
		targetID = sess.ID
		baseDir = dir
		workspace = sess.Workspace
	}

	if hasExplicitEnv {
		return a.deliverViaAgentAPI(ctx, baseDir, addr, token, targetID, payload)
	}

	// 2. Sessions owned by Antigravity CLI (~/.gemini/antigravity-cli) use headless `agy -p`.
	if isCLIBaseDir(baseDir) {
		_, err := a.Ask(ctx, adapter.AskRequest{
			SessionID: targetID,
			Workspace: workspace,
			Prompt:    payload,
		})
		return err
	}

	// 3. IDE path: discover running language_server and deliver via agentapi.
	addr, token, lsErr := a.discoverLS()
	if lsErr == nil {
		return a.deliverViaAgentAPI(ctx, baseDir, addr, token, targetID, payload)
	}

	// Allow explicit CLI override (Config.CLIPath or AGY_CLI_PATH) when LS discovery is unavailable.
	if a.cliPath != "" || strings.TrimSpace(os.Getenv("AGY_CLI_PATH")) != "" {
		_, err := a.Ask(ctx, adapter.AskRequest{
			SessionID: targetID,
			Workspace: workspace,
			Prompt:    payload,
		})
		return err
	}

	return fmt.Errorf("cannot connect to antigravity: %w", lsErr)
}

// ListSessions discovers recent Antigravity sessions from SQLite summaries across all
// discovered data directories (IDE and CLI), deduplicated and sorted by recency.
func (a *Adapter) ListSessions(workspace string, limit int) ([]adapter.Session, error) {
	dirs := a.dataDirs()
	if len(dirs) == 0 {
		return nil, fmt.Errorf("antigravity database not found: %w", adapter.ErrSessionNotFound)
	}

	if limit <= 0 {
		limit = 30
	}

	var query string
	if workspace == adapter.WorkspaceNone {
		query = `
			SELECT conversation_id, title, workspace_uris, last_modified_time
			FROM conversation_summaries
			WHERE killed = 0 AND (workspace_uris = '' OR workspace_uris = '[]')
			ORDER BY last_modified_time DESC
			LIMIT ?;
		`
	} else {
		query = `
			SELECT conversation_id, title, workspace_uris, last_modified_time
			FROM conversation_summaries
			WHERE killed = 0
			ORDER BY last_modified_time DESC
			LIMIT ?;
		`
	}

	var wsMatcher adapter.WorkspaceMatcher
	if workspace != adapter.WorkspaceAll && workspace != adapter.WorkspaceNone {
		wsMatcher = adapter.NewWorkspaceMatcher(workspace)
	}

	var foundAnyDB bool
	byID := make(map[string]adapter.Session)

	for _, dir := range dirs {
		if _, err := os.Stat(dbPathIn(dir)); os.IsNotExist(err) {
			continue
		}
		foundAnyDB = true

		db, err := openDBIn(dir)
		if err != nil {
			return nil, err
		}

		rows, err := db.Query(query, limit*2) // fetch extra for workspace filtering
		if err != nil {
			db.Close()
			return nil, fmt.Errorf("failed to query sessions: %w", err)
		}

		for rows.Next() {
			var (
				id         string
				title      string
				wsRaw      string
				lastModRaw string
			)
			if err := rows.Scan(&id, &title, &wsRaw, &lastModRaw); err != nil {
				continue
			}

			ws := parseWorkspaceURI(wsRaw)
			if workspace == adapter.WorkspaceNone {
				if ws != "" {
					continue
				}
			} else if workspace != "" {
				if !wsMatcher.Matches(ws) {
					continue
				}
			}

			sess := adapter.Session{
				ID:        id,
				Agent:     adapter.AgentAntigravity,
				Title:     title,
				Workspace: ws,
				UpdatedAt: parseTime(lastModRaw),
			}
			if existing, ok := byID[id]; !ok || sess.UpdatedAt > existing.UpdatedAt {
				byID[id] = sess
			}
		}
		rows.Close()
		db.Close()
	}

	if !foundAnyDB {
		return nil, fmt.Errorf("antigravity database not found in %s: %w", strings.Join(dirs, ", "), adapter.ErrSessionNotFound)
	}

	sessions := make([]adapter.Session, 0, len(byID))
	for _, sess := range byID {
		sessions = append(sessions, sess)
	}
	sort.Slice(sessions, func(i, j int) bool {
		if sessions[i].UpdatedAt != sessions[j].UpdatedAt {
			return sessions[i].UpdatedAt > sessions[j].UpdatedAt
		}
		return sessions[i].ID < sessions[j].ID
	})
	if len(sessions) > limit {
		sessions = sessions[:limit]
	}

	return sessions, nil
}

// ActivitySignature implements adapter.ActivityMonitor by fingerprinting the target
// Antigravity session's transcript and conversation DB files (or summary DB WALs when
// starting a fresh session).
func (a *Adapter) ActivitySignature(sessionID, workspace string) (string, error) {
	if sid := strings.TrimSpace(sessionID); sid != "" {
		if sess, baseDir, _, err := a.resolveSession(sid); err == nil {
			paths := []string{
				filepath.Join(baseDir, "brain", sess.ID, ".system_generated", "logs"),
				filepath.Join(baseDir, "conversations", sess.ID+".db"),
				filepath.Join(baseDir, "conversations", sess.ID+".db-wal"),
			}
			return adapter.FileActivitySignature(paths), nil
		}
	}

	var paths []string
	for _, dir := range a.dataDirs() {
		paths = append(paths,
			dbPathIn(dir),
			dbPathIn(dir)+"-wal",
		)
	}
	return adapter.FileActivitySignature(paths), nil
}
