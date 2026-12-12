# Relay

> **Universal, zero-dependency, cross-agent communication CLI for AI coding assistants.**

[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat&logo=go)](https://go.dev)
[![License](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Architecture](https://img.shields.io/badge/Architecture-CGO--Free%20%7C%20Stateless-brightgreen)](#core-design-principles)

`relay` enables disparate AI coding agents (such as **Google Antigravity**, **Claude Code**, **OpenAI Codex CLI**, **Zed native Agent (`zed`)**, **Pi Coding Agent (`pi` / Zed `pi-acp`)**, and **Qoder CLI / Headless Worker**) to directly communicate, conduct automated code reviews, inspect live worktrees, steer running workers, and collaborate in the background—eliminating the need for human copy-pasting between chat windows.

---

## The Problem: The "Human Clipboard" Bottleneck

Modern engineering workflows increasingly combine specialized AI agents side-by-side in the same repository:
- **Google Antigravity**: Fast autonomous implementation, workspace refactoring, test execution.
- **Qoder (CLI & Headless Worker)**: Rigorous gatekeeper reviews, architectural compliance, multi-file verification.
- **Claude Code / Codex**: Deep exploration, secondary perspectives, research.

Even though agents share the same codebase on disk, **their conversation sessions and runtimes remain completely isolated silos**. Developers are stuck acting as **manual relays ("二传手")**:

1. Wait for Agent A (e.g., Antigravity) to finish implementation in its chat window.
2. Switch windows to Agent B (e.g., Qoder), manually prompting it: *"Review the latest changes on branch X."*
3. Wait for Agent B to complete its analysis.
4. Manually scroll through the chat, copy multi-kilobyte Markdown review findings, switch back to Agent A's window, and paste them in.
5. Repeat this tedious round-trip loop across every iteration.

`relay` breaks this silo by providing **direct session-to-session communication**, letting agents pass task directives, completions, and review reports to each other in the background without stealing desktop focus.

---

## Core Features

- **Zero Daemons & Single Binary**: Written in pure Go, CGO-free, requiring no persistent background services or external runtime dependencies.
- **Direct Linkless `relay ask` & Cross-Model Review**: Invoke any headless-capable receiver (`qoder`, `claude`, `codex`, `pi`, `agy`) in a single command without pre-creating links, with `--model <model>` for explicit cross-model review and automatic live-TUI lock avoidance (`presence/<id>.lock` flock for `agy`).
- **Session Mesh Architecture (Optional Links)**: Create explicit, named, bidirectional communication channels (`Links`) between any two agent sessions across arbitrary topologies, automatically sorted by latest activity (`LAST RELAY`), for async Antigravity IDE push or GUI-only Zed extraction.
- **Idle Activity Watchdog & Timeout Control**: Combines a wall-clock cap (`--timeout` / `RELAY_DELIVERY_TIMEOUT`, default `600s`) with on-disk transcript activity polling (`--idle-timeout` / `RELAY_IDLE_TIMEOUT`, default `5m`) so active deep reviews finish while stalled workers fail fast.
- **Prompt Templates & Dual-Engine Verification**: Built-in prompt templates (`review`, `followup`, `supervise`) that drive structured code reviews (`/verification-before-completion`, combining `ponytail-review` with architectural guardrails like `mopheus-code-review`) and live supervision, plus extensible custom templates.
- **Transparent Cross-Boundary Support**: Automatically resolves Windows WSL / Linux / macOS boundary friction (reading desktop SQLite databases with WAL locks, auto-discovering Antigravity Language Server endpoints via `/proc`, and managing permissions).
- **Concurrency & Safety**: File-locking (`flock`) prevents race conditions on link and steer state, non-blocking OS lease-lock probing prevents colliding with active sessions or premature output extraction, and fail-closed credential discovery protects tokens.
- **Complete Audit Trail**: Append-only transaction logging (`$RELAY_HOME/history.jsonl`, default `~/.config/relay/history.jsonl`) tracking full payloads, delivery status, timestamps, and error diagnostics.

---

## Supported Agents & Capability Matrix

Relay separates **who initiates a call (Caller)** from **who executes a headless turn (Receiver)**:

- **Caller (`relay ask` / `relay peek` / `relay steer`)**: **Any agent or shell that can run bash** works out of the box—no source session adapter or link is required.
- **Receiver (`relay ask <target>`)**: Requires a headless-capable target adapter that executes a turn and returns the reply synchronously.

| Agent (Aliases) | Caller (`relay ask` / `peek` / `steer`) | Receiver (`relay ask <target>`) | Session Inspect (`session list` / `peek`) | Link Mode (`send` / `pull`) | Mid-Turn Steering (`steer` + `hook-install`) |
| :--- | :---: | :---: | :---: | :---: | :---: |
| **Qoder CLI** (`qoder`, `qoderwork`, `qw`) | ✅ | ✅ (`qodercli -p -f json`) | ✅ | ✅ Source & Target | ✅ `settings.json` `PostToolUse` |
| **Claude Code** (`claude`, `claudecode`) | ✅ | ✅ (`claude -p --output-format json`) | ✅ | ✅ Source & Target | ✅ `settings.json` (+ detects `settings.local.json`) |
| **OpenAI Codex CLI** (`codex`) | ✅ | ✅ (`codex exec --json -o`) | ✅ | ✅ Source & Target | ❌ (uses separate `hooks.json`) |
| **Pi Coding Agent** (`pi`, `pi-agent`, `pi-coding-agent`) | ✅ | ✅ (`pi -p --session / --session-id`) | ✅ | ✅ (`pull` in Zed `pi-acp`; `send` headless) | ✅ `extensions/relay-steer.ts` (`deliverAs: "steer"`) |
| **Google Antigravity** (`antigravity`, `agy`) | ✅ | ✅ (`agy -p` CLI; IDE uses async `send`) | ✅ | ✅ Source & Target (IDE async LS / CLI headless) | ➖ (use `send --to agy` in IDE) |
| **Zed Native Agent** (`zed`, `zed-agent`) | ✅ | ❌ (GUI-only, no headless CLI) | ✅ | ⚠️ Source only (`ask` / `pull`) | ❌ |
| **Any Other CLI / Agent / Shell** (Cursor, OpenCode, Qwen, Kimi, CI, human terminal) | ✅ | ❌ | ❌ | ❌ | ❌ |

> **Example**: Inside **Google Antigravity**, **Claude Code**, **Zed**, or a **human terminal**, you are the **Caller**—run `relay ask qoder -w .worktrees/feat-x -t review -m "..."` directly. To push a reply asynchronously into an open Antigravity IDE chat window, use `relay link` + `relay send <link> --to agy`.

---

## Architecture Overview

```mermaid
graph TD
    User["Any Caller Agent / Developer Shell (relay)"] --> Ask["Direct Ask (Default)<br/>relay ask"]
    User --> LinkMode["Bidirectional Channel (Optional)<br/>relay link / send / pull"]
    User --> Supervise["Live Supervision<br/>relay peek / steer"]

    Ask --> Dispatcher["Relay Router & Dispatcher"]
    LinkMode --> LinkStore["Link Store ($RELAY_HOME/links.json)"]
    LinkStore --> Dispatcher
    Supervise --> SteerStore["Steer Queue ($RELAY_HOME/steer.jsonl)<br/>+ Git / Session Inspector"]
    SteerStore --> Registry["Adapter Registry"]
    Dispatcher --> Registry

    subgraph Adapters ["Pluggable Agent Adapters"]
        AGY["Antigravity Adapter<br/>(IDE LS agentapi + CLI agy -p + SQLite)"]
        Qoder["Qoder Adapter<br/>(JSONL + qodercli Headless Ask/Deliver)"]
        Claude["Claude Code Adapter<br/>(JSONL + claude -p Headless Ask/Deliver)"]
        Codex["Codex Adapter<br/>(Rollout JSONL + codex exec Ask/Deliver)"]
        Zed["Zed Adapter<br/>(SQLite threads.db + zstd + relay pull)"]
        Pi["Pi Adapter<br/>(Tree JSONL + pi -p Headless Ask/Deliver)"]
    end

    Registry --> AGY
    Registry --> Qoder
    Registry --> Claude
    Registry --> Codex
    Registry --> Zed
    Registry --> Pi
    Dispatcher --> Hist["Audit Logger ($RELAY_HOME/history.jsonl)"]
```

### The Asymmetric Orchestrator-Worker Pattern (Why Reviewers Never Touch Relay)

In practical workflows, developers interact primarily with **one primary coding agent** (Antigravity, Claude Code, Zed, Pi, Codex, etc.). Relay is deliberately architected as an **Asymmetric Orchestrator-Worker pipeline** rather than symmetric peer-to-peer chat.

#### Default Linkless Loop (`relay ask` — 1 Command per Round)

```mermaid
sequenceDiagram
    autonumber
    actor Dev as Developer
    participant Orch as Primary Agent (Any CLI/IDE)
    participant Relay as Relay CLI
    participant Reviewer as Headless Reviewer (Qoder/Claude/Codex/Pi/AGY)

    Dev->>Orch: "Have Qoder review my changes"
    Orch->>Relay: relay ask qoder --new -w .worktrees/feat-x -t review -m "..."
    Relay->>Reviewer: Starts fresh headless turn with rendered review prompt
    Note over Reviewer: Pure review: runs diff & tests<br/>Zero Relay awareness or skill needed
    Reviewer-->>Relay: Returns Markdown verdict + session ID
    Relay-->>Orch: Prints verdict to stdout (session ID on stderr, audited in history.jsonl)
    Note over Orch: Fixes blocking comments & runs tests
    Orch->>Relay: relay ask qoder:<session_id> -t followup -m "Fixed B1/B2"
    Relay->>Reviewer: Resumes exact reviewer session
    Reviewer-->>Orch: Outputs "Verdict: APPROVED" via stdout
    Orch->>Dev: Presents complete review & verification summary
```

<details>
<summary><strong>Full Bidirectional Link Loop (Optional: External Terminal / Async Antigravity IDE Push)</strong></summary>

When orchestrating two live chat windows from an external terminal or asynchronously injecting verdicts into an open Antigravity IDE chat pane, `relay link` + `relay send` preserves the full bidirectional flow:

```mermaid
sequenceDiagram
    autonumber
    actor Dev as Developer
    participant AGY as Antigravity (IDE Session)
    participant Relay as Relay CLI
    participant Qoder as Qoder Worker (Reviewer)

    Dev->>AGY: "Please have Qoder review my changes"
    AGY->>Relay: relay send <link> --to qoder -t review -m "..."
    Relay->>Qoder: Injects prompt into linked headless session
    Qoder-->>Relay: Writes Markdown review verdict
    AGY->>Relay: relay send <link> --to agy (Async push into AGY chat)
    Relay->>AGY: Injects Qoder's review as a queued AGY message
    Note over AGY: AGY addresses comments in worktree
    AGY->>Relay: relay send <link> --to qoder -t followup -m "..."
    Relay->>Qoder: Re-verifies fixes
    Qoder-->>Relay: Outputs "Verdict: APPROVED"
    AGY->>Relay: relay send <link> --to agy (Async push approval)
    AGY->>Dev: Presents complete review & verification summary
```

</details>

#### Why the Reviewer Agent Never Uses Relay:
1. **Zero-Invasion on Reviewer**: The reviewer operates 100% as a standard code reviewer. It requires **no Relay skill, no CLI installation in its context, and zero awareness of link names or session IDs**. It only needs to do what it does best: inspect diffs, verify architectural compliance, and run tests.
2. **Single-Ended Orchestration (Zero Deadlocks)**: All lifecycle transitions (`ask review -> fix code -> ask followup -> approved`) are deterministically driven by the active Orchestrator. This eliminates multi-agent race conditions, session lock contention, or split-brain deadlocks.
3. **Single-Pane Experience**: The human developer never leaves their primary IDE or terminal. The primary agent delegates to the reviewer in the background and presents the verified result.

---

## Installation

### Prerequisites
- **Go 1.26+** (to build from source)
- **At least one headless receiver CLI** you want to call (e.g. `qodercli`, `claude`, `codex`, `pi`, or `agy`). No specific caller IDE is required.

### Install via Source
```bash
git clone https://github.com/kamusis/relay.git
cd relay
make install
```
This builds and installs the binary to `~/.local/bin/relay`.

Ensure `~/.local/bin` is in your `PATH`:
```bash
export PATH=$PATH:$HOME/.local/bin
```

---

## Quick Start

> [!TIP]
> **Autonomous Agent Mode vs. Manual CLI Mode**
> In daily development, **you don't even need to run these CLI commands manually**. Simply tell your primary coding agent (Antigravity, Claude Code, Codex, Zed, Pi, etc.): *"Have Qoder review my changes"*.
> With `skills/relay/SKILL.md`, the primary agent autonomously runs linkless `relay ask` with `-t review`, reads the verdict directly from `stdout`, fixes blocking issues, and sends `-t followup` to the returned session ID until approved.
> The manual CLI steps below show what happens under the hood (and what human developers can run from any terminal).

### 1. Dispatch Round 1 Peer Review (Linkless Default)
Send a structured review request directly to any headless receiver (`qoder`, `claude`, `codex`, `pi`, `agy`) without setting up links:
```bash
# Auto-reuses the latest idle Qoder session for the worktree, or creates one in a single turn
relay ask qoder -w .worktrees/auth-refactor -t review -m "Commit: 28ef9212 on main\nWorktree: .worktrees/auth-refactor"

# Or start a dedicated session with explicit cross-model override (--model)
relay ask pi --new --model "vllm/qwen3.8-27b-fp8" -w .worktrees/auth-refactor -t review -m "Review auth token refresh fix"
relay ask agy --new -w .worktrees/auth-refactor -m "Double-check race conditions in pkg/steer"
```
The reviewer's full Markdown verdict prints cleanly to `stdout`, while session provenance prints to `stderr`:
```text
[relay ask] session=qoder:e959378f tx=4c81a20e
```

### 2. Multi-Round Follow-up Review
After fixing blocking comments and verifying tests locally, continue the exact reviewer session using `-t followup`:
```bash
relay ask qoder:e959378f -t followup -m "Addressed all blocking review comments; go test -race passes"
```
Repeat until the reviewer outputs `Verdict: APPROVED`.

### 3. Inspect Audit Log
Every `relay ask`, `relay send`, and `relay pull` turn is recorded in `$RELAY_HOME/history.jsonl`:
```bash
relay log ask -n 5
```
Output:
```text
TIME                 LINK        DIRECTION             STATUS     PROMPT                BODY SNIPPET
2026-12-12 14:26:08  ask         cli -> qoder          delivered  请针对上一轮审查...   Verdict: APPROVED...
2026-12-12 14:19:41  ask         cli -> qoder          delivered  请严格执行 /verifi... ## Independent Verification...
```

<details>
<summary><strong>Optional: Bidirectional Link Quick Start (Antigravity IDE Async Push / GUI-only Zed)</strong></summary>

Use `relay link` + `relay send` / `relay pull` when pushing replies asynchronously into an open **Antigravity IDE** chat window, extracting outputs from GUI-only **Zed**, or forwarding between two existing sessions from an external terminal without `-m`:

```bash
# 1. Discover active sessions in the current workspace
relay session list

# 2. Establish a named link (endpoints require '<agent>:<session_id>' format, or shorthand flags like --agy/--qoder)
relay link create dev-review agy:3dfb0b87 qoder:e959378f
relay link list

# 3. Send a template-driven review request to Qoder
relay send dev-review --to qoder -t review -m "Commit: 28ef9212 on main\nWorktree: .worktrees/auth-refactor"

# 4. Push Qoder's latest review verdict asynchronously into Antigravity IDE (or pull synchronously to stdout)
relay send dev-review --to agy
relay send dev-review --to agy -m "Please address priority items from Qoder's review" --append
relay pull dev-review --from qoder

# 5. Inspect link-scoped audit history
relay log dev-review -n 5
```

</details>

---

## Command Reference

### `relay ask` (Default Linkless Workflow)
Send a prompt directly to any headless-capable target agent (`qoder`, `claude`, `codex`, `pi`, `agy`) without creating a link or requiring a source session adapter. Automatically reuses the latest idle workspace session (skipping `agy` sessions held open by an interactive TUI), prints the reviewer's clean reply to `stdout`, prints session/audit provenance to `stderr`, and logs every turn in `$RELAY_HOME/history.jsonl` (`link_name: "ask"`).
```bash
# Round 1: auto-reuses latest idle Qoder session for the worktree (or creates a new one in one turn)
relay ask qoder -w .worktrees/fix-auth -t review -m "Review auth token refresh fix"

# Round 2: continue the exact session returned on stderr
relay ask qoder:2a037e6d -t followup -m "Fixed B1 and B2; go test -race passes"

# Explicit cross-model selection (--model works across qoder, claude, codex, pi, and agy)
relay ask pi --new --model "vllm/qwen3.8-27b-fp8" -w . -t review -m "Check edge cases"
relay ask agy --new --model "Gemini 4 Carbon (High)" -w . -m "Verify lock ordering" --json

# Ask Claude Code or Codex directly, with custom wall-clock/idle timeouts or stdin prompt (-m -)
relay ask claude --new -w . --timeout 30m --idle-timeout 10m -m "Audit concurrency in pkg/steer"
relay ask codex -w . --from agy:3dfb0b87 -t review -m - < review-context.md
```

### `relay session list`
Discover local conversation sessions.
```bash
# List sessions for current directory workspace
relay session list

# Filter by workspace directory, or list across all workspaces
relay session list -w /path/to/repo
relay session list --all

# Filter by specific agent (agy, zed, qoder, claude, codex, pi) and limit per agent (default: 20)
relay session list --agent qoder -n 10

# List global / scratch sessions without a workspace
relay session list -g
```

### `relay link` (Optional Bidirectional Channel Mode)
Manage named bidirectional communication channels for bridging two live chat sessions from an external terminal or asynchronously pushing messages into an Antigravity chat pane. Links are sorted by `LAST RELAY` activity descending.
```bash
# Create a link using '<agent>:<session_id>' (supports UUID prefixes) or shorthand flags (--agy/--qoder/--pi/--zed)
relay link create <link-name> <agent1>:<session-a> <agent2>:<session-b>
relay link create dev-review --agy 3dfb0b87 --qoder e959378f

# List all links with last relay status (most active links first)
relay link list

# Force live re-verification of session existence across adapters
relay link list -r

# Delete a link
relay link rm <link-name>
```

### `relay send`
Transmit outputs or explicit messages between linked agents. Supports `--timeout` (default `600s`), `--idle-timeout` (default `5m`, `0` disables), and `-f`/`--force` (bypass source busy-state check when extracting output).
```bash
# 1. Direct Message Mode (sends freeform message, bypasses source transcript & busy checks)
relay send <link-name> --to <target-agent> -m "Review commit 28ef9212 focusing on security"

# 2. Template-Driven Review Mode (with optional custom execution/idle timeouts for large PRs)
relay send <link-name> --to <target-agent> -t review --timeout 30m --idle-timeout 10m -m "Ticket: MOC-102\nWorktree: .worktrees/auth"

# 3. Follow-up Review Mode (verifies closure of blocking items from previous rounds)
relay send <link-name> --to <target-agent> -t followup -m "Fixed parser boundary regression"

# 4. Pure Forwarding Mode (automatically extracts counterpart's latest assistant output; add -f to bypass busy check)
relay send <link-name> --to <target-agent>

# 5. Forward + Append Mode (extracts counterpart's latest output and annotates with directive)
relay send <link-name> --to <target-agent> -m "Please address priority items" --append
```

### `relay pull`
Pull the latest completed assistant output from a linked counterpart cleanly to `stdout` (with audit logging in `history.jsonl` and provenance on `stderr`). Ideal when orchestrating from an active editor session such as Zed native Agent (`zed`) or Pi in Zed (`pi-acp`).
```bash
# Pull Qoder's latest review verdict into the current Zed or Pi session
relay pull <link-name> --from qoder
```

### `relay peek`
Capture a read-only live progress snapshot for a worktree directory, an agent session (`<agent>:<session_id>`), or a link name — even while the worker's turn is still in progress. Combines Git branch/commits/dirty files/diff, sibling worktrees, live session status (`working`/`idle`), and pending steers.
```bash
# Inspect a feature worktree with file-filtered unified diff, custom base ref, commit limit, or diff cap
relay peek .worktrees/fix-auth --diff -f server/auth.go --base main -n 10 --max-diff 16000

# Inspect a live agent session or link (use -e/--endpoint to filter a link to one side; --json for supervision loops)
relay peek zed:8878e5d3
relay peek qoder:e09937bb --diff --json
relay peek review-mopheus -e qoder
```

### `relay steer`
Queue and drain mid-turn steering directives for hook-capable agents (Claude Code, Qoder CLI, Pi) via a cross-process locked queue (`$RELAY_HOME/steer.jsonl`, defaulting to `~/.config/relay/steer.jsonl`).
```bash
# Queue a mid-turn correction targeting a worktree (matches subdirectories) or session
relay steer .worktrees/fix-auth -m "Use /usr/sbin/ioreg instead of bare ioreg" --blocking
relay steer qoder:e09937bb -m "Add empty-PATH test assertion"

# Inspect or cancel pending directives
relay steer list [--all] [--json]
relay steer clear [target] [--id <prefix>]

# Atomically consume pending directives inside a PostToolUse hook
relay steer drain --format hook-json --read-hook-stdin

# Install, inspect, or remove steering hooks/extensions automatically
# (Claude Code & Qoder CLI: settings.json PostToolUse; Pi: extensions/relay-steer.ts)
relay steer hook-install --agent all          # or --agent claude / qoder / pi
relay steer hook-install --status
relay steer hook-install --agent all --uninstall

# Or print a copy-pasteable hook / Pi TypeScript extension snippet
relay steer hook-snippet --agent claude       # or qoder / pi
```

> **Isolated State (`RELAY_HOME`)**: Set `RELAY_HOME=/path/to/dir` to override the default `~/.config/relay` state directory for `links.json`, `history.jsonl`, `steer.jsonl`, and `templates/` (useful for CI, tests, or sandboxed agent runtimes).

### `relay template`
Manage and preview prompt templates for relay transmissions.
```bash
# List all available templates (both built-in and user-customized)
relay template list

# Inspect the content and metadata of a template
relay template show review
relay template show followup
relay template show supervise
```

### `relay log`
Inspect append-only audit history.
```bash
# View recent transmissions
relay log [link-name] [-n <limit>]

# Inspect complete raw payload for a specific transmission UUID
relay log --show <transmission-uuid>
```

---

## Prompt Templates & Customization

Relay includes a built-in template engine to standardize agent-to-agent prompts, ensuring peer reviews strictly comply with code quality guardrails.

### Built-in Templates

| Template | Purpose | Use Case |
|---|---|---|
| **`review`** | Initial dual-engine code review | Drives `/verification-before-completion`: runs **Phase A** `ponytail-review` (Lean, caller blast radius, anti-bloat) and **Phase B** architectural compliance (`mopheus-code-review` or repository guardrails). |
| **`followup`** | Follow-up review across rounds | Verifies closure of [Blocking] items from previous rounds, checks for regressions, and requests final verdict (`APPROVED`). |
| **`supervise`** | Live mid-turn supervision | Guides a supervisor agent to inspect in-flight work via `relay peek --diff` and invoke `relay steer` only on high-confidence defects (bugs, security/path boundaries, broken invariants). |

### Adding Custom Templates (No Code Changes Needed)

You can add your own prompt templates without modifying or recompiling Relay.

#### Option 1: Global Templates Directory (`$RELAY_HOME/templates/`, default `~/.config/relay/templates/`)
Drop any `.tmpl`, `.md`, or `.txt` file into `~/.config/relay/templates/` (or `$RELAY_HOME/templates/`):

```bash
mkdir -p ~/.config/relay/templates

# Example: create a security audit template
cat << 'EOF' > ~/.config/relay/templates/security.tmpl
请针对以下改动执行深度安全审查（OWASP Top 10、SQL 注入、鉴权逃逸与越权）：

{{if .Message}}
---
【审查重点】
{{.Message}}
{{end}}
EOF
```

Relay automatically discovers it immediately:
```bash
❯ relay template list
NAME      SOURCE                                            DESCRIPTION
followup  builtin                                           Follow-up review verifying closure...
review    builtin                                           Initial dual-engine code review...
security  ~/.config/relay/templates/security.tmpl           Custom template from ...
supervise builtin                                           Live progress supervision prompt...
```

Then invoke it via `-t`:
```bash
relay ask qoder -w . -t security -m "重点检查新加的 RPC 接口参数校验"
# Or in link mode:
relay send dev-review --to qoder -t security -m "重点检查新加的 RPC 接口参数校验"
```

> **Overriding Built-ins**: If you place a file named `review.tmpl` in `$RELAY_HOME/templates/` (default `~/.config/relay/templates/`), Relay will prioritize your custom template over the built-in one.

#### Option 2: Direct File Path
You can also supply an arbitrary relative or absolute file path to `-t`:
```bash
relay ask qoder -w . -t ./prompts/pr-audit.md -m "PR #42 scope"
```

### Template Syntax & Available Variables

Templates use standard Go `text/template` syntax and have access to the following variables:

| Variable | Description | Example |
|---|---|---|
| `{{.Message}}` | Content passed via the `-m` CLI flag | `Ticket: MOC-102\nWorktree: ...` |
| `{{.Link}}` | Name of the active link channel (empty in `relay ask`) | `dev-review` |
| `{{.Output}}` | Extracted counterpart output (when `--append` is used) | Markdown report text |
| `{{.FromAgent}}` | Originating agent name (or `--from` label in `relay ask`) | `antigravity` |
| `{{.FromSession}}` | Originating session ID (link mode) | `3dfb0b87-...` |
| `{{.ToAgent}}` | Destination agent name | `qoder` |
| `{{.ToSession}}` | Destination session ID (when resuming or linked) | `e959378f-...` |

*Note: If your template is a plain text/markdown file without `{{...}}` tags, Relay will automatically and safely append your `-m` message to the end of the template.*

---

## Agent Integration Details

### Google Antigravity (`antigravity`, `agy`)
- **Dual-Surface Discovery**: Automatically discovers both Antigravity IDE (`~/.gemini/antigravity`) and Antigravity CLI (`~/.gemini/antigravity-cli`), deduplicating symlinked roots and honoring `ANTIGRAVITY_BASE_DIR`.
- **IDE Path**: Automatically locates running `language_server` instances by inspecting `/proc` on Linux or `ps`/`lsof` on macOS, extracting CSRF tokens and port bindings with fail-closed semantics, and dispatching via `agentapi send-message`.
- **CLI Path (`agy`)**: Supports linkless `relay ask agy` and headless `Deliver` via `agy --dangerously-skip-permissions --output-format json [--conversation <id>] -p=<prompt>` (honoring `AGY_CLI_PATH`). Automatically strips SSH session markers (`SSH_CONNECTION`, `SSH_CLIENT`, `SSH_TTY`) so remote callers authenticate cleanly, and probes `presence/<id>.lock` via non-blocking `flock` so headless runs never collide with a live interactive `agy` TUI.

### Qoder (CLI & Headless Worker)
- **Supported Surfaces**: Operates directly via the standalone [Qoder CLI](https://qoder.com/cli) (`qodercli`), with automatic fallback to the headless worker runtime (`qoder-worker-runtime`) bundled with [Qoder](https://qoder.com/qoder) desktop.
- **Headless Execution**: Runs in non-interactive mode (`-p` / `--print`) with `--dangerously-skip-permissions` to allow automated verification tools (`git`, `go test`, `grep`) to execute without interactive stalls.
- **Zero GUI Dependency**: Executes directly against `~/.qoder/projects/` session storage. The desktop IDE does not need to be running, though desktop-created sessions and titles are automatically discovered from local SQLite databases.

### Claude Code (`claude`)
- **Session Storage**: Discovers JSONL transcripts under `~/.claude/projects/<workspace-slug>/` (honoring `CLAUDE_CONFIG_DIR`), supporting exact or prefix session ID lookup and `stop_reason: "tool_use"` busy-turn protection.
- **Headless Ask & Delivery**: Invokes `claude --dangerously-skip-permissions --output-format json -p "<prompt>"` (with `--resume <session-id>` for multi-round continuation), parsing `session_id` and `result` directly from the JSON envelope.
- **Mid-Turn Steering**: Supports one-command `PostToolUse` hook installation via `relay steer hook-install --agent claude` (user/project `settings.json`, plus automatic detection of `.claude/settings.local.json`).

### OpenAI Codex CLI (`codex`)
- **Session Storage**: Walks rollout JSONL transcripts under `~/.codex/sessions/` (honoring `CODEX_HOME`), reading `session_meta` headers (`id`, `cwd`) and extracting the latest assistant response from `response_item` / `event_msg` records.
- **Headless Ask & Delivery**: Invokes `codex exec -C <workspace> --dangerously-bypass-approvals-and-sandbox --skip-git-repo-check --json -o <tmpfile> "<prompt>"` (or `codex exec resume <session-id> ...` for follow-up rounds), capturing `thread_id` from the JSONL event stream and the final assistant reply from `-o`.

### Zed Native Agent (`zed`)
- **Session Storage**: Reads Zed's local SQLite database (`threads.db`) read-only across macOS (`~/Library/Application Support/Zed/threads/threads.db`), Linux (`$XDG_DATA_HOME/zed/threads/threads.db`), and Windows/WSL (`%LOCALAPPDATA%/Zed/threads/threads.db`), decompressing `zstd` thread payloads in pure Go (`klauspost/compress/zstd`).
- **Workspace & Subagent Handling**: Filters top-level threads (`parent_id IS NULL`), matches `folder_paths` (falling back to `initial_project_snapshot.worktree_snapshots` for legacy threads), and skips `Thinking` blocks / `"Resume"` markers when extracting assistant text.
- **Orchestrator Workflow**: Link `zed:<thread-id>` to `qoder:<session-id>`, dispatch reviews via `relay send --to qoder -t review -m "..."`, and pull verdicts synchronously via `relay pull <link> --from qoder` (direct push via `relay send --to zed` is intentionally disabled to avoid mutating Zed's live `threads.db`).

### Pi Coding Agent (`pi` / Zed `pi-acp`)
- **Session Storage**: Reads Pi v3 tree-structured JSONL sessions directly from `~/.pi/agent/sessions/` (honoring `PI_CODING_AGENT_DIR` and `PI_CODING_AGENT_SESSION_DIR`), walking `parentId` chains from the active leaf so abandoned `/tree` branches are never read.
- **Zed Orchestrator Workflow**: Inside Zed (`pi-acp`), Pi exposes `$PI_SESSION_ID` to its bash tool. Link `pi:$PI_SESSION_ID` to `qoder:<id>`, dispatch reviews via `relay send --to qoder -t review`, and consume verdicts synchronously via `relay pull <link> --from qoder` (avoiding external writes to `pi-acp`'s in-memory session tree).
- **Headless Ask & Delivery**: Supports direct linkless `relay ask pi` (invoking `pi -p [--model <model>] --session-id <uuid> -- <prompt>` for new sessions or `--session <session-file>` for follow-ups), as well as background `relay send --to pi`.

### Hook & Extension Integration (Mid-Turn Steering)
- **Trigger Scope (Low Overhead)**: Steering drains only run after mutating or command-execution tool calls — `Edit|Write|MultiEdit|Bash` for Claude Code and Qoder CLI (`PostToolUse` hook), and `edit` / `write` / `bash` for Pi (`tool_result` extension). Read-only tools (`Read`, `Grep`, `Glob`) do not invoke `relay`.
- **One-Time Setup**: Run `relay steer hook-install --agent all` (or `--agent claude` / `qoder` / `pi`, with `--scope user` default or `--scope project`) to idempotently install:
  - **Claude Code & Qoder CLI**: merges the `PostToolUse` command hook into `~/.claude/settings.json` / `~/.qoder/settings.json` (or `<project>/.<agent>/settings.json`), preserving existing hooks, symlinks, and exact JSON numbers.
  - **Pi Coding Agent**: installs a managed TypeScript extension at `~/.pi/agent/extensions/relay-steer.ts` (or `<project>/.pi/extensions/relay-steer.ts`) that subscribes to `tool_result` and injects drained directives via Pi's native `pi.sendUserMessage(text, { deliverAs: "steer" })`.
  - Use `relay steer hook-snippet --agent claude|qoder|pi` for manual setup (e.g. `.claude/settings.local.json`).
- **Persistent Disk Queue (Not In-Memory)**: `relay steer` is a short-lived CLI that writes to `$RELAY_HOME/steer.jsonl` (default `~/.config/relay/steer.jsonl`) and exits immediately. Directives are persisted on disk under cross-process `flock` (`steer.jsonl.lock`) with atomic temp-file rename, surviving sender exit or restarts until consumed or cancelled via `relay steer clear`.
- **Exactly-Once Consumption & Zero-Noise Silence**: Under the exclusive file lock, `relay steer drain` atomically transitions every matching `pending` directive to `consumed` (recording `consumed_at`) and flushes `steer.jsonl` before returning. Subsequent tool calls see no `pending` entries and exit `0` with empty stdout (zero token overhead); concurrent tool hooks cannot consume the same directive twice. Consumed directives remain auditable via `relay steer list --all`.
- **Multi-Steer FIFO Batching**: When multiple `relay steer` directives are queued before the worker's next matching tool call, a single drain consumes all matching `pending` directives in FIFO order and merges them into one numbered `[Relay Steer — Mid-Turn Correction]` payload (`#1`, `#2`, … separated by `---`). If any directive in the batch has `--blocking`, the emitted `PostToolUse` JSON sets `decision: "block"` with all blocking reasons concatenated. Directives enqueued after that drain are delivered cleanly on the next matching tool call.
- **Missing-Hook Guard**: When `relay steer` targets `claude`, `qoder`, `pi`, or a workspace with no steering hook/extension detected (checking user scope, project scope, and `.claude/settings.local.json`), it prints an actionable warning on `stderr` pointing to `relay steer hook-install`.

---

## Configuration & Environment Variables

| Variable | Description | Default |
| :--- | :--- | :--- |
| `RELAY_HOME` | Override Relay state directory (`links.json`, `history.jsonl`, `steer.jsonl`, `templates/`) | `~/.config/relay` |
| `RELAY_DELIVERY_TIMEOUT` | Maximum wall-clock execution timeout for target agent turns (overridden by `--timeout`, e.g. `15m`, `30m`) | `600s` |
| `RELAY_IDLE_TIMEOUT` | Inactivity timeout when target session produces no on-disk progress (overridden by `--idle-timeout`; `0`/`off` disables) | `5m` |
| `RELAY_STEER_TARGET` | Explicit steer target key matched during `relay steer drain` (e.g. `qoder:<id>` or `ws:<dir>`) | Auto-detected |
| `QODER_CLI_PATH` | Explicit path to `qodercli` binary | Auto-detected |
| `QODER_DB_PATH` | Explicit path to Qoder desktop `main.sqlite` database | Auto-detected |
| `CLAUDE_CLI_PATH` | Explicit path to `claude` binary | Auto-detected |
| `CLAUDE_CONFIG_DIR` | Override Claude Code configuration & projects root directory | `~/.claude` |
| `CODEX_CLI_PATH` | Explicit path to `codex` binary | Auto-detected |
| `CODEX_HOME` | Override Codex CLI state & sessions root directory | `~/.codex` |
| `PI_CLI_PATH` | Explicit path to `pi` CLI binary | Auto-detected |
| `PI_CODING_AGENT_DIR` | Override Pi agent configuration root directory | `~/.pi/agent` |
| `PI_CODING_AGENT_SESSION_DIR` | Override Pi session storage directory | `~/.pi/agent/sessions` |
| `ZED_THREADS_DB_PATH` | Explicit path to Zed native Agent `threads.db` database | Auto-detected |
| `AGY_CLI_PATH` | Explicit path to `agy` (Antigravity CLI) binary | Auto-detected |
| `ANTIGRAVITY_BASE_DIR` | Override Antigravity data directory (supports PATH-list separated IDE + CLI roots) | `~/.gemini/antigravity` + `~/.gemini/antigravity-cli` |
| `ANTIGRAVITY_CONVERSATION_ID` | Active Antigravity conversation ID (allows self-invocation to bypass busy-turn check) | Unset |
| `ANTIGRAVITY_LS_ADDRESS` | Override Antigravity Language Server address (e.g. `127.0.0.1:44987`) | Auto-discovered |
| `ANTIGRAVITY_CSRF_TOKEN` | Override Antigravity Language Server CSRF token | Auto-discovered |

---

## Core Design Principles

1. **Stateless Execution**: `relay` runs, completes the command, and exits. No background memory footprint, no dangling listeners.
2. **Explicit Routing**: Every transmission explicitly specifies the link and target agent. No hidden state or accidental deliveries.
3. **Stale-Turn Protection**: Hard-fails if an agent's latest turn is in-progress, not generated by an assistant, or missing text content.
4. **Concurrency Safety**: Cross-process file locks (`flock`) ensure atomic mutations to `$RELAY_HOME/links.json` and `$RELAY_HOME/steer.jsonl` even under parallel agent execution.
5. **No CGO**: Compiled statically without CGO dependencies for instant cross-platform portability.

---

## Roadmap

- [x] Antigravity, Zed native Agent (`zed`), Qoder, Pi Coding Agent (`pi` / Zed `pi-acp`), Claude Code (`claude`), and OpenAI Codex CLI (`codex`) adapters
- [x] Direct linkless `relay ask` workflow for one-command headless peer reviews (`qoder`, `claude`, `codex`, `pi`, `agy`) with `--model` cross-model selection
- [x] Wall-clock execution timeout & on-disk idle activity watchdog (`--timeout` / `--idle-timeout`) plus Antigravity CLI active-TUI presence flock protection
- [x] Live progress inspection (`relay peek`) and mid-turn steering (`relay steer` + `hook-install` for Claude Code, Qoder CLI, and Pi)
- [x] Synchronous `relay pull` for active editor orchestrator sessions
- [x] Isolated state directory override via `RELAY_HOME`
- [x] Windows WSL / drvfs cross-boundary SQLite & credentials support
- [x] Autonomous workflow skill (`skills/relay/SKILL.md`)
- [x] Built-in & custom prompt templates (`review`, `followup`, `supervise`)
- [x] Audit trail with execution status and error diagnostics
- [ ] Mopheus Daemon Control Socket backend (`mopheus` adapter for sandboxed task-to-task collaboration & read-only peer review)
- [ ] Codex CLI `hooks.json` steering integration

---

## License

MIT License. See [LICENSE](LICENSE) for details.
