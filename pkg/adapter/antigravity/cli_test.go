package antigravity

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kamusis/relay/pkg/adapter"
	_ "modernc.org/sqlite"
)

func seedAntigravityRoot(t *testing.T, dir string, rows []struct {
	id, title, ws, mod string
	idle, killed       int
	reply              string
}) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "conversation_summaries.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`
		CREATE TABLE conversation_summaries (
			conversation_id TEXT PRIMARY KEY,
			title TEXT,
			workspace_uris TEXT,
			last_modified_time DATETIME,
			not_fully_idle NUMERIC DEFAULT 0,
			killed NUMERIC DEFAULT 0
		);
	`)
	if err != nil {
		t.Fatalf("create table: %v", err)
	}

	for _, r := range rows {
		wsJSON := ""
		if r.ws != "" {
			wsJSON = `["file://` + r.ws + `"]`
		}
		if _, err := db.Exec(
			`INSERT INTO conversation_summaries VALUES (?, ?, ?, ?, ?, ?)`,
			r.id, r.title, wsJSON, r.mod, r.idle, r.killed,
		); err != nil {
			t.Fatalf("insert row %s: %v", r.id, err)
		}
		if r.reply != "" {
			logDir := filepath.Join(dir, "brain", r.id, ".system_generated", "logs")
			if err := os.MkdirAll(logDir, 0o755); err != nil {
				t.Fatalf("mkdir logs: %v", err)
			}
			line := `{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","content":"` + r.reply + `"}` + "\n"
			if err := os.WriteFile(filepath.Join(logDir, "transcript.jsonl"), []byte(line), 0o600); err != nil {
				t.Fatalf("write transcript: %v", err)
			}
		}
	}
}

func TestAutoDiscoverCLIDataDirOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ANTIGRAVITY_BASE_DIR", "")

	cliDir := filepath.Join(home, ".gemini", "antigravity-cli")
	seedAntigravityRoot(t, cliDir, []struct {
		id, title, ws, mod string
		idle, killed       int
		reply              string
	}{
		{
			id:    "950e05e3-3ea9-4f9f-9060-e197d3fa96ff",
			title: "CLI Only Session",
			ws:    home,
			mod:   "2026-12-12 09:00:00",
			reply: "hello from antigravity cli",
		},
	})

	ad := New()
	sessions, err := ad.ListSessions("", 10)
	if err != nil {
		t.Fatalf("ListSessions() error = %v", err)
	}
	if len(sessions) != 1 || sessions[0].ID != "950e05e3-3ea9-4f9f-9060-e197d3fa96ff" {
		t.Fatalf("unexpected sessions: %+v", sessions)
	}

	sess, err := ad.GetSession("950e05e3")
	if err != nil {
		t.Fatalf("GetSession(prefix) error = %v", err)
	}
	if sess.Title != "CLI Only Session" {
		t.Fatalf("unexpected title: %q", sess.Title)
	}

	out, err := ad.GetLatestAssistantOutput("950e05e3")
	if err != nil {
		t.Fatalf("GetLatestAssistantOutput() error = %v", err)
	}
	if out != "hello from antigravity cli" {
		t.Fatalf("unexpected output: %q", out)
	}
}

func TestAutoDiscoverIDEAndCLIMergeAndSymlinkDedupe(t *testing.T) {
	t.Run("merge IDE and CLI roots", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("ANTIGRAVITY_BASE_DIR", "")

		ideDir := filepath.Join(home, ".gemini", "antigravity")
		cliDir := filepath.Join(home, ".gemini", "antigravity-cli")

		seedAntigravityRoot(t, ideDir, []struct {
			id, title, ws, mod string
			idle, killed       int
			reply              string
		}{
			{id: "ide-1111-0000", title: "IDE Session", ws: home, mod: "2026-12-12 08:00:00", reply: "ide reply"},
		})
		seedAntigravityRoot(t, cliDir, []struct {
			id, title, ws, mod string
			idle, killed       int
			reply              string
		}{
			{id: "cli-2222-0000", title: "CLI Session", ws: home, mod: "2026-12-12 09:00:00", reply: "cli reply"},
		})

		ad := New()
		list, err := ad.ListSessions("", 10)
		if err != nil {
			t.Fatalf("ListSessions() error = %v", err)
		}
		if len(list) != 2 {
			t.Fatalf("expected 2 merged sessions, got %d: %+v", len(list), list)
		}
		// CLI session is newer and should appear first
		if list[0].ID != "cli-2222-0000" || list[1].ID != "ide-1111-0000" {
			t.Fatalf("unexpected order: %+v", list)
		}

		ideOut, err := ad.GetLatestAssistantOutput("ide-1111")
		if err != nil || ideOut != "ide reply" {
			t.Fatalf("expected 'ide reply', got (%q, %v)", ideOut, err)
		}
		cliOut, err := ad.GetLatestAssistantOutput("cli-2222")
		if err != nil || cliOut != "cli reply" {
			t.Fatalf("expected 'cli reply', got (%q, %v)", cliOut, err)
		}
	})

	t.Run("symlink antigravity to antigravity-cli deduplicates cleanly", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("ANTIGRAVITY_BASE_DIR", "")

		cliDir := filepath.Join(home, ".gemini", "antigravity-cli")
		seedAntigravityRoot(t, cliDir, []struct {
			id, title, ws, mod string
			idle, killed       int
			reply              string
		}{
			{id: "cli-only-3333", title: "Single CLI Session", ws: home, mod: "2026-12-12 10:00:00", reply: "ok"},
		})
		ideSymlink := filepath.Join(home, ".gemini", "antigravity")
		if err := os.Symlink("antigravity-cli", ideSymlink); err != nil {
			t.Fatalf("symlink: %v", err)
		}

		ad := New()
		list, err := ad.ListSessions("", 10)
		if err != nil {
			t.Fatalf("ListSessions() error = %v", err)
		}
		if len(list) != 1 {
			t.Fatalf("expected 1 deduplicated session, got %d: %+v", len(list), list)
		}

		_, dir, _, err := ad.resolveSession("cli-only-3333")
		if err != nil {
			t.Fatalf("resolveSession() error = %v", err)
		}
		if !isCLIBaseDir(dir) {
			t.Fatalf("expected canonical dir %q to be detected as CLI dir", dir)
		}
	})
}

func TestEnvBaseDirOverride(t *testing.T) {
	customDir := filepath.Join(t.TempDir(), "custom-agy")
	seedAntigravityRoot(t, customDir, []struct {
		id, title, ws, mod string
		idle, killed       int
		reply              string
	}{
		{id: "custom-4444", title: "Custom Env Session", ws: customDir, mod: "2026-12-12 11:00:00", reply: "custom"},
	})
	t.Setenv("ANTIGRAVITY_BASE_DIR", customDir)

	ad := New()
	list, err := ad.ListSessions("", 10)
	if err != nil {
		t.Fatalf("ListSessions() error = %v", err)
	}
	if len(list) != 1 || list[0].ID != "custom-4444" {
		t.Fatalf("unexpected sessions from ANTIGRAVITY_BASE_DIR: %+v", list)
	}
}

func TestDeliverFailClosedOnPartialLSEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ANTIGRAVITY_BASE_DIR", "")
	cliDir := filepath.Join(home, ".gemini", "antigravity-cli")
	seedAntigravityRoot(t, cliDir, []struct {
		id, title, ws, mod string
		idle, killed       int
		reply              string
	}{
		{id: "cli-5555", title: "CLI Session", ws: home, mod: "2026-12-12 11:00:00"},
	})

	ad := New()
	tx := adapter.Transmission{
		LinkName:    "test-link",
		FromAgent:   adapter.AgentClaude,
		FromSession: "src-1",
		ToAgent:     adapter.AgentAntigravity,
		ToSession:   "cli-5555",
		Body:        "hello",
	}

	t.Setenv("ANTIGRAVITY_LS_ADDRESS", "localhost:12345")
	t.Setenv("ANTIGRAVITY_CSRF_TOKEN", "")
	if err := ad.Deliver(context.Background(), tx); err == nil || !strings.Contains(err.Error(), "ANTIGRAVITY_CSRF_TOKEN is missing") {
		t.Fatalf("expected fail-closed missing token error, got: %v", err)
	}

	t.Setenv("ANTIGRAVITY_LS_ADDRESS", "")
	t.Setenv("ANTIGRAVITY_CSRF_TOKEN", "fake-token")
	if err := ad.Deliver(context.Background(), tx); err == nil || !strings.Contains(err.Error(), "ANTIGRAVITY_LS_ADDRESS is missing") {
		t.Fatalf("expected fail-closed missing address error, got: %v", err)
	}
}

func TestDeliverCLISessionUsesHeadlessAgyAndSanitizesEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake binary test runs on unix")
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ANTIGRAVITY_BASE_DIR", "")
	t.Setenv("ANTIGRAVITY_LS_ADDRESS", "")
	t.Setenv("ANTIGRAVITY_CSRF_TOKEN", "")
	// Simulate SSH caller + parent conversation env vars that must be stripped
	t.Setenv("SSH_CONNECTION", "10.0.0.1 12345 10.0.0.2 22")
	t.Setenv("SSH_CLIENT", "10.0.0.1 12345 22")
	t.Setenv("SSH_TTY", "/dev/pts/1")
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "parent-conv-id")
	t.Setenv("ANTIGRAVITY_PROJECT_ID", "parent-proj-id")

	ws := filepath.Join(home, "work")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatalf("mkdir ws: %v", err)
	}

	cliDir := filepath.Join(home, ".gemini", "antigravity-cli")
	seedAntigravityRoot(t, cliDir, []struct {
		id, title, ws, mod string
		idle, killed       int
		reply              string
	}{
		{id: "950e05e3-3ea9-4f9f-9060-e197d3fa96ff", title: "CLI Target", ws: ws, mod: "2026-12-12 11:00:00"},
	})

	captureFile := filepath.Join(home, "captured.txt")
	fakeAgy := filepath.Join(home, "fake-agy")
	script := `#!/bin/sh
{
  echo "PWD=$(pwd)"
  echo "SSH_CONNECTION=${SSH_CONNECTION:-UNSET}"
  echo "SSH_CLIENT=${SSH_CLIENT:-UNSET}"
  echo "SSH_TTY=${SSH_TTY:-UNSET}"
  echo "ANTIGRAVITY_LS_ADDRESS=${ANTIGRAVITY_LS_ADDRESS:-UNSET}"
  echo "ANTIGRAVITY_CSRF_TOKEN=${ANTIGRAVITY_CSRF_TOKEN:-UNSET}"
  echo "ANTIGRAVITY_CONVERSATION_ID=${ANTIGRAVITY_CONVERSATION_ID:-UNSET}"
  echo "ANTIGRAVITY_PROJECT_ID=${ANTIGRAVITY_PROJECT_ID:-UNSET}"
  for a in "$@"; do
    echo "ARG=$a"
  done
} > "` + captureFile + `"
printf '%s\n' '{"conversation_id":"950e05e3-3ea9-4f9f-9060-e197d3fa96ff","status":"SUCCESS","response":"CLI reply OK\n"}'
`
	if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake agy: %v", err)
	}

	ad := New(Config{CLIPath: fakeAgy})
	ad.discoverLSFn = func() (string, string, error) {
		return "", "", errors.New("no language_server running")
	}

	err := ad.Deliver(context.Background(), adapter.Transmission{
		LinkName:    "muse-agy",
		FromAgent:   adapter.AgentAntigravity,
		FromSession: "11404cd9",
		ToAgent:     adapter.AgentAntigravity,
		ToSession:   "950e05e3",
		Body:        "diagnose wake-on-lan",
	})
	if err != nil {
		t.Fatalf("Deliver() error = %v", err)
	}

	raw, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatalf("read capture: %v", err)
	}
	captured := string(raw)

	for _, want := range []string{
		"SSH_CONNECTION=UNSET",
		"SSH_CLIENT=UNSET",
		"SSH_TTY=UNSET",
		"ANTIGRAVITY_LS_ADDRESS=UNSET",
		"ANTIGRAVITY_CSRF_TOKEN=UNSET",
		"ANTIGRAVITY_CONVERSATION_ID=UNSET",
		"ANTIGRAVITY_PROJECT_ID=UNSET",
		"ARG=--dangerously-skip-permissions",
		"ARG=--output-format",
		"ARG=json",
		"ARG=--conversation",
		"ARG=950e05e3-3ea9-4f9f-9060-e197d3fa96ff",
		"ARG=-p=[Relay from antigravity",
		"diagnose wake-on-lan",
	} {
		if !strings.Contains(captured, want) {
			t.Errorf("expected captured invocation to contain %q, got:\n%s", want, captured)
		}
	}
}

func TestDeliverIDESessionPreservesAgentAPIAndFailsClosed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake binary test runs on unix")
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ANTIGRAVITY_BASE_DIR", "")
	t.Setenv("ANTIGRAVITY_LS_ADDRESS", "")
	t.Setenv("ANTIGRAVITY_CSRF_TOKEN", "")
	t.Setenv("AGY_CLI_PATH", "")

	ideDir := filepath.Join(home, ".gemini", "antigravity")
	seedAntigravityRoot(t, ideDir, []struct {
		id, title, ws, mod string
		idle, killed       int
		reply              string
	}{
		{id: "ide-9999-aaaa", title: "IDE Target", ws: home, mod: "2026-12-12 11:00:00"},
	})

	binDir := filepath.Join(ideDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	captureFile := filepath.Join(home, "agentapi-capture.txt")
	fakeAgentAPI := filepath.Join(binDir, "agentapi")
	script := `#!/bin/sh
{
  echo "ADDR=$ANTIGRAVITY_LS_ADDRESS"
  echo "TOKEN_LEN=${#ANTIGRAVITY_CSRF_TOKEN}"
  echo "CMD=$1"
  echo "TO=$2"
} > "` + captureFile + `"
`
	if err := os.WriteFile(fakeAgentAPI, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake agentapi: %v", err)
	}

	tx := adapter.Transmission{
		LinkName:    "ide-link",
		FromAgent:   adapter.AgentClaude,
		FromSession: "c1",
		ToAgent:     adapter.AgentAntigravity,
		ToSession:   "ide-9999",
		Body:        "hello ide",
	}

	// 1. IDE discoverLS succeeds -> uses agentapi with discovered address + token
	ad := New()
	ad.discoverLSFn = func() (string, string, error) {
		return "localhost:44987", "secret-csrf-token-1234", nil
	}
	if err := ad.Deliver(context.Background(), tx); err != nil {
		t.Fatalf("Deliver(IDE) error = %v", err)
	}
	got, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatalf("read agentapi capture: %v", err)
	}
	for _, want := range []string{"ADDR=localhost:44987", "TOKEN_LEN=22", "CMD=send-message", "TO=ide-9999-aaaa"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("expected agentapi capture to contain %q, got:\n%s", want, string(got))
		}
	}

	// 2. IDE discoverLS fails and no explicit CLI override -> fails closed
	ad.discoverLSFn = func() (string, string, error) {
		return "", "", errors.New("no active antigravity language_server process found")
	}
	if err := ad.Deliver(context.Background(), tx); err == nil || !strings.Contains(err.Error(), "no active antigravity language_server") {
		t.Fatalf("expected IDE fail-closed error, got: %v", err)
	}

	// 3. Explicit ANTIGRAVITY_LS_ADDRESS + ANTIGRAVITY_CSRF_TOKEN pair bypasses discoverLS and uses agentapi
	t.Setenv("ANTIGRAVITY_LS_ADDRESS", "localhost:51234")
	t.Setenv("ANTIGRAVITY_CSRF_TOKEN", "explicit-csrf-token-9999")
	if err := ad.Deliver(context.Background(), tx); err != nil {
		t.Fatalf("Deliver(explicit env) error = %v", err)
	}
	got, err = os.ReadFile(captureFile)
	if err != nil {
		t.Fatalf("read explicit agentapi capture: %v", err)
	}
	for _, want := range []string{"ADDR=localhost:51234", "TOKEN_LEN=24", "CMD=send-message", "TO=ide-9999-aaaa"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("expected explicit agentapi capture to contain %q, got:\n%s", want, string(got))
		}
	}
}

func TestAskAndParseAgyResultJSON(t *testing.T) {
	// 1. Unit test JSON parser
	cases := []struct {
		name    string
		raw     string
		wantSID string
		wantOut string
		wantErr bool
		wantOK  bool
	}{
		{
			name:    "standard agy success",
			raw:     `{"conversation_id":"611e943c-39e5-418c-8d75-856e1f64f818","status":"SUCCESS","response":"PONG_TEST_1\n","num_turns":1}`,
			wantSID: "611e943c-39e5-418c-8d75-856e1f64f818",
			wantOut: "PONG_TEST_1",
			wantErr: false,
			wantOK:  true,
		},
		{
			name:    "diagnostic lines before error json",
			raw:     "error: invalid model\n{\"conversation_id\":\"\",\"status\":\"ERROR\",\"response\":\"\",\"error\":\"model not recognized\"}",
			wantSID: "",
			wantOut: "",
			wantErr: true,
			wantOK:  true,
		},
		{
			name:    "claude-style fallback json",
			raw:     `{"type":"result","session_id":"sess-legacy","result":"ok","is_error":false}`,
			wantSID: "sess-legacy",
			wantOut: "ok",
			wantErr: false,
			wantOK:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sid, out, _, isErr, ok := parseAgyResultJSON([]byte(tc.raw))
			if ok != tc.wantOK || isErr != tc.wantErr || sid != tc.wantSID || out != tc.wantOut {
				t.Fatalf("got (sid=%q, out=%q, isErr=%v, ok=%v), want (%q, %q, %v, %v)",
					sid, out, isErr, ok, tc.wantSID, tc.wantOut, tc.wantErr, tc.wantOK)
			}
		})
	}

	if runtime.GOOS == "windows" {
		return
	}

	// 2. End-to-end Ask with fake CLI returning fresh conversation ID and forwarding --model
	tmp := t.TempDir()
	argsFile := filepath.Join(tmp, "agy-args.txt")
	fakeAgy := filepath.Join(tmp, "fake-agy")
	script := `#!/bin/sh
printf '%s\n' "$@" > "` + argsFile + `"
printf '%s\n' '{"conversation_id":"new-conv-7777","status":"SUCCESS","response":"Verdict: APPROVED\n"}'
`
	if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake agy: %v", err)
	}

	ad := New(Config{BaseDir: tmp, CLIPath: fakeAgy})
	resp, err := ad.Ask(context.Background(), adapter.AskRequest{
		Workspace: tmp,
		Model:     "Gemini 4 Carbon (High)",
		Prompt:    "Review this diff",
	})
	if err != nil {
		t.Fatalf("Ask() error = %v", err)
	}
	if resp.SessionID != "new-conv-7777" || resp.Output != "Verdict: APPROVED" {
		t.Fatalf("unexpected Ask response: %+v", resp)
	}
	argvBytes, _ := os.ReadFile(argsFile)
	if !strings.Contains(string(argvBytes), "--model\nGemini 4 Carbon (High)\n") {
		t.Fatalf("expected --model flag forwarded to agy, got:\n%s", string(argvBytes))
	}
}

func TestActivitySignatureDetectsTranscriptGrowth(t *testing.T) {
	cliDir := filepath.Join(t.TempDir(), "antigravity-cli")
	seedAntigravityRoot(t, cliDir, []struct {
		id, title, ws, mod string
		idle, killed       int
		reply              string
	}{
		{id: "act-1234", title: "Active", ws: cliDir, mod: "2026-12-12 11:00:00", reply: "turn 1"},
	})

	ad := New(Config{BaseDir: cliDir})
	sig1, err := ad.ActivitySignature("act-1234", cliDir)
	if err != nil || sig1 == "" {
		t.Fatalf("expected non-empty initial signature, got (%q, %v)", sig1, err)
	}

	txPath := transcriptPathIn(cliDir, "act-1234")
	f, err := os.OpenFile(txPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("open transcript: %v", err)
	}
	_, _ = f.WriteString(`{"step_index":2,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","content":"turn 2"}` + "\n")
	f.Close()

	sig2, err := ad.ActivitySignature("act-1234", cliDir)
	if err != nil || sig2 == "" {
		t.Fatalf("expected non-empty updated signature, got (%q, %v)", sig2, err)
	}
	if sig1 == sig2 {
		t.Fatalf("expected ActivitySignature to change after transcript growth")
	}
}

func TestActiveTUIPresenceLockGuard(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("flock presence lock probe runs on unix")
	}

	tmp := t.TempDir()
	cliDir := filepath.Join(tmp, "antigravity-cli")
	sid := "busy-tui-950e05e3"
	seedAntigravityRoot(t, cliDir, []struct {
		id, title, ws, mod string
		idle, killed       int
		reply              string
	}{
		{id: sid, title: "Open TUI Session", ws: tmp, mod: "2026-12-12 11:00:00", reply: "tui reply"},
	})

	fakeAgy := filepath.Join(tmp, "fake-agy")
	script := `#!/bin/sh
printf '%s\n' '{"conversation_id":"busy-tui-950e05e3","status":"SUCCESS","response":"resumed ok\n"}'
`
	if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake agy: %v", err)
	}

	lockPath := presenceLockPathIn(cliDir, sid)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("mkdir presence: %v", err)
	}
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatalf("open lock file: %v", err)
	}
	defer lockFile.Close()

	if err := lockPresenceFile(lockFile); err != nil {
		t.Fatalf("lock presence file: %v", err)
	}

	ad := New(Config{BaseDir: cliDir, CLIPath: fakeAgy})
	if !ad.IsSessionActiveElsewhere(sid) {
		t.Fatalf("expected IsSessionActiveElsewhere(%q) == true while flock held", sid)
	}

	// Explicit Ask targeting the locked TUI session must fail fast
	_, err = ad.Ask(context.Background(), adapter.AskRequest{
		SessionID: sid,
		Workspace: tmp,
		Prompt:    "hello",
	})
	if err == nil || !strings.Contains(err.Error(), "currently open in an active agy TUI") {
		t.Fatalf("expected active TUI lock error from Ask, got: %v", err)
	}

	// Deliver targeting the locked CLI session must also fail fast
	t.Setenv("ANTIGRAVITY_LS_ADDRESS", "")
	t.Setenv("ANTIGRAVITY_CSRF_TOKEN", "")
	err = ad.Deliver(context.Background(), adapter.Transmission{
		LinkName:    "test",
		FromAgent:   adapter.AgentClaude,
		FromSession: "c1",
		ToAgent:     adapter.AgentAntigravity,
		ToSession:   sid,
		Body:        "hello",
	})
	if err == nil || !strings.Contains(err.Error(), "currently open in an active agy TUI") {
		t.Fatalf("expected active TUI lock error from Deliver, got: %v", err)
	}

	// Once the TUI releases the presence lock, both IsSessionActiveElsewhere and Ask succeed
	if err := unlockPresenceFile(lockFile); err != nil {
		t.Fatalf("unlock presence file: %v", err)
	}
	if ad.IsSessionActiveElsewhere(sid) {
		t.Fatalf("expected IsSessionActiveElsewhere(%q) == false after unlock", sid)
	}
	resp, err := ad.Ask(context.Background(), adapter.AskRequest{
		SessionID: sid,
		Workspace: tmp,
		Prompt:    "hello after close",
	})
	if err != nil {
		t.Fatalf("expected Ask to succeed after unlock, got: %v", err)
	}
	if resp.Output != "resumed ok" {
		t.Fatalf("unexpected Ask output after unlock: %+v", resp)
	}
}
