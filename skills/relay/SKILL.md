---
name: relay
description: Cross-agent communication, direct headless peer review (`relay ask`), live progress inspection (`relay peek`), and mid-turn steering (`relay steer`) across Qoder CLI, Claude Code, Codex CLI, Pi Coding Agent, Google Antigravity (CLI & IDE), and Zed. Use whenever the user asks to have another agent review code, ask Qoder/Claude/Codex/Pi/Antigravity for a second opinion, inspect in-flight worktrees/sessions, steer a running worker, or bridge sessions via links (e.g., "让 qoder 审一下当前代码", "用 claude/codex/agy 复核", "relay ask", "relay peek", "relay steer", "把 agy 会话发给 qoder", "relay send", "relay pull"). Always default to linkless one-command `relay ask` (works from any agent or shell); only fall back to `relay link`/`send`/`pull` when `ask` is unavailable (e.g., async push into an open Antigravity IDE chat window, pulling from GUI-only Zed, or external terminal forwarding without `-m`).
---

# Relay: Cross-Agent Communication & Peer Review

This skill orchestrates cross-agent peer review, live supervision, and session bridging using the `relay` CLI (`~/.local/bin/relay`).

- **Default mode (`relay ask`)**: Linkless, one-command synchronous invocation of headless targets (`qoder`, `claude`, `codex`, `pi`, `agy`). Works from **any** calling agent that can run bash (Antigravity, Claude Code, Codex, Zed, Pi, external/remote agents over SSH, or a human terminal) without needing a source session adapter or pre-created link.
- **Fallback bidirectional channel mode (`relay link` / `send` / `pull`)**: Use **only** when `relay ask` cannot satisfy the workflow—specifically: asynchronously pushing a reply into an open **Antigravity IDE** chat window, extracting output from GUI-only **Zed**, or bridging two existing sessions from an external terminal without `-m`.

---

## 1. Quick CLI Reference

Ensure `~/.local/bin` is in `PATH`:
```bash
export PATH=$PATH:$HOME/.local/bin
```

| Operation | Command |
| :--- | :--- |
| **Ask / Peer Review (Default)** | `relay ask <qoder\|claude\|codex\|pi\|agy>[:id] -w <worktree> [--model <model>] [-t review\|followup] -m "<prompt>" [--timeout 15m] [--idle-timeout 5m] [--new] [--json]` |
| **Peek Live Progress** | `relay peek <worktree\|agent:id\|link> [--diff] [-f <file>] [--json]` |
| **Steer (Hook Agents)** | `relay steer <worktree\|agent:id> -m "<correction>" [--blocking]` |
| **Steer Queue & Hook** | `relay steer list [--all]` / `relay steer hook-install --agent all\|claude\|qoder\|pi [--status\|--uninstall]` / `relay steer drain --format hook-json --read-hook-stdin` |
| **List Sessions** | `relay session list [--agent qoder\|claude\|codex\|pi\|agy\|zed] [-w <workspace>] [-g]` |
| **View Audit Log** | `relay log [ask\|<link-name>] [-n <limit>]` |
| **Bidirectional Link (Optional)** | `relay link create <name> <src> <tgt>` / `relay send <name> --to <agent> [--timeout 15m] [--idle-timeout 5m]` / `relay pull <name> --from <agent>` |

---

## 2. Default Peer-Review Workflow (`relay ask` — No Link Required)

Whenever the user asks to **"让 qoder 审一下当前代码"** (or asks Claude Code / Codex / Pi / Antigravity CLI to review, diagnose, or double-check work), **always prefer `relay ask` first**:

### Step 1: Dispatch Round 1 Review (1 Command)
```bash
relay ask qoder -w <worktree_path> -t review -m "工单: <工单标题/ID>\nWorktree: <worktree_path>\n分支: <branch_name>\n【重点关注】<关注模块或改动说明>"
# Or talk directly to Antigravity CLI (`agy`) or Pi with an explicit model override:
relay ask agy --new -w <worktree_path> -m "<prompt>" --json
relay ask pi --new --model "vllm/qwen3.8-27b-fp8" -w <worktree_path> -t review -m "<prompt>"
```
- **Zero setup & live-TUI safety**: When given a bare agent name (`qoder`, `claude`, `codex`, `pi`, `agy`), `relay ask` automatically reuses the most recently updated idle session in `<worktree_path>` — skipping any `agy` session currently held open by an interactive TUI (`presence/<id>.lock`) — or creates a fresh headless session on the fly in the same single turn (pass `--new` to always start a dedicated session).
- **Explicit model override (`--model`)**: Pass `--model <model>` (e.g., `vllm/qwen3.8-27b-fp8`, `minimax-cn/MiniMax-M4`, `Gemini 4 Carbon (High)`) to force a specific reviewer model—essential for cross-model review when only a single agent harness is installed.
- **Clean output & provenance**: The reviewer's full reply is printed directly to `stdout` (immediately readable by the calling agent), while `[relay ask] session=<agent>:<short_id> tx=<tx_id>` is printed to `stderr` and audited in `$RELAY_HOME/history.jsonl` (`link_name: "ask"`).
- **Templates**: `-t review` drives `/verification-before-completion` (Phase A `ponytail-review` + Phase B architectural guardrails). Omit `-t` for freeform ad-hoc questions (`relay ask claude -w . -m "Check edge cases in pkg/steer"`, `relay ask agy --new -w . -m "..."`).
- **Target choice**: Works identically across all headless receivers: `qoder`, `claude`, `codex`, `pi`, `agy`.

### Step 2: Multi-Round Convergence Loop (If Changes Requested)
If Round 1 returns `Verdict: CHANGES REQUESTED`:
1. Implement the required fixes in the worktree and run local verification (`go test`, `vitest`, `pnpm typecheck`, etc.).
2. Send Round 2+ fix evidence to the **exact reviewer session ID** printed on `stderr` in Step 1 using `-t followup`:
   ```bash
   relay ask qoder:<session_id> -t followup -m "已针对上一轮评审意见完成整改：1. ...; 2. ...。验证已全部通过，请核验阻断项闭环并给出终审裁决。"
   ```
3. Repeat until the reviewer outputs `Verdict: APPROVED`.

### Template Management
- List built-in and custom templates: `relay template list`
- Preview a template: `relay template show review` / `followup` / `supervise`
- Custom templates live in `$RELAY_HOME/templates/*.tmpl` (default `~/.config/relay/templates/*.tmpl`).

---

## 3. Live Progress Inspection & Mid-Turn Steering (`peek` + `steer`)

For observing a worker agent while it is still executing (without waiting for its turn to finish) and injecting high-signal corrections into hook-capable agents (Claude Code, Qoder CLI, Pi):

1. **Inspect Live Progress (`relay peek`)**:
   ```bash
   # Inspect a worktree directly (branch, commits, dirty files, sibling worktrees, active sessions, pending steers)
   relay peek .worktrees/fix-moc-1385 --diff -f server/internal/util/platform_darwin.go

   # Inspect by agent session or link name (works even while the agent turn is in progress)
   relay peek zed:8878e5d3
   relay peek qoder:e09937bb --diff --json
   relay peek claude:652e7f08
   ```
2. **Inject Mid-Turn Correction (`relay steer`) — Hook-Capable Agents**:
   - Queue a correction ONLY for high-confidence defects (hard bugs, broken security/path invariants, scope drift) — never interrupt workers for style nitpicks:
   ```bash
   # Target a feature worktree (automatically matches any hook running inside that worktree or its subdirectories)
   relay steer .worktrees/fix-moc-1385 -m "Use /usr/sbin/ioreg instead of bare ioreg" --blocking

   # Or target a specific hook-capable session
   relay steer qoder:e09937bb -m "Add empty-PATH test assertion"
   ```
   - Inspect or cancel queued directives: `relay steer list [--all]` / `relay steer clear [target] [--id <prefix>]`.
3. **Configure Worker Hook / Extension (One-Time Setup)**:
   - Install idempotently for Claude Code (`~/.claude/settings.json`), Qoder CLI (`~/.qoder/settings.json`), and Pi (`~/.pi/agent/extensions/relay-steer.ts`) — preserves all existing settings/hooks; takes effect on the next session:
     ```bash
     relay steer hook-install --agent all          # or --agent claude / qoder / pi (--scope user|project)
     relay steer hook-install --status             # inspect installation status
     relay steer hook-install --agent all --uninstall
     ```
   - For manual setups (including `.claude/settings.local.json`), print a ready-to-paste config or TypeScript extension via `relay steer hook-snippet --agent claude|qoder|pi`.
   - If `relay steer` is called while no hook/extension is installed for the target (checking user scope, project scope, and `.claude/settings.local.json`), it emits a warning on `stderr` so queued directives never sit silently unconsumed.
   - Claude Code and Qoder CLI hooks run `relay steer drain --format hook-json --read-hook-stdin` (silent exit `0` when empty; emits `PostToolUse` `additionalContext` JSON when directives match). Pi's `relay-steer.ts` extension hooks `tool_result` and injects drained text via `pi.sendUserMessage(text, { deliverAs: "steer" })`.
   - Set `RELAY_HOME=/path/to/dir` to isolate all Relay state (`links.json`, `history.jsonl`, `steer.jsonl`, `templates/`) from `~/.config/relay`.
4. **Supervisor Prompt Template**:
   - Built-in template `supervise` (`relay template show supervise`) encodes the high-signal supervision checklist.

---

## 4. Fallback Bidirectional Link Mode (Only When `relay ask` Cannot Be Used)

For headless targets (`qoder`, `claude`, `codex`, `pi`, `agy` CLI), always prefer **`relay ask`** instead of `link` + `send` + `pull` (it avoids extra boilerplate and eliminates `send` -> `pull` transcript races).

Use `relay link` + `relay send` / `relay pull` only when `relay ask` does not apply:
- Pushing a message asynchronously into an open **Antigravity IDE** chat window (`relay send <link> --to agy`);
- Extracting outputs from GUI-only **Zed Native Agent** (`relay pull` / `relay send` with Zed as source); or
- Bridging two existing sessions from an **external terminal** without re-typing `-m` (auto-forwarding the source session's latest assistant turn).

```bash
# 1. Discover sessions on both ends
relay session list -w <workspace>

# 2. Bind a named link (supports UUID prefixes)
relay link create review-<repo> agy:<agy_id> qoder:<qoder_id>

# 3. Forward between endpoints (omit -m to auto-extract source's latest assistant turn)
relay send review-<repo> --to qoder -t review -m "<context>"
relay send review-<repo> --to agy                    # Async push into Antigravity chat
relay pull review-<repo> --from qoder                # Synchronous stdout pull (safe for Zed/Pi)
```
*(Note: `relay send <link> --to zed` is intentionally disabled to avoid mutating Zed's live `threads.db`; use `relay ask` or `relay pull` instead.)*

---

## 5. Failure Triage & Guardrails

- **ABSOLUTE RED LINE: Never Bypass Relay by Reading Private Session Files**:
  - **NEVER** use `tail ~/.qoder/projects/*.jsonl | jq`, `cat`, or direct SQLite queries to "peek" or "extract" counterpart outputs behind Relay's back.
  - All inspection and cross-agent exchange must flow through `relay ask` / `relay peek` / `relay send` / `relay pull`.
- **Handling Busy / Active-TUI State**:
  - Multi-tool deep reviews typically take 30–120 seconds (`source agent '...' is currently busy generating output`). Wait 5–10 seconds and re-run the Relay command rather than reading raw files.
  - If targeting an `agy` session fails with `currently open in an active agy TUI`, do **not** bypass the lock—start a dedicated session with `relay ask agy --new -w <workspace>` and continue subsequent rounds against the returned `session_id`.
- **Exit code 127 (`qodercli` / `claude` / `codex` / `agy` not found)**:
  Ensure `PATH` includes `~/.local/bin` and `/opt/homebrew/bin` (or set `QODER_CLI_PATH` / `CLAUDE_CLI_PATH` / `CODEX_CLI_PATH` / `PI_CLI_PATH` / `AGY_CLI_PATH`).
- **Exit code 1 (`Not logged in · Please run /login`)**:
  Run `qodercli login` (or `claude login` / `codex login` / `agy`) once to authorize the headless worker. (For `agy` over SSH, Relay automatically strips `SSH_CONNECTION`/`SSH_CLIENT`/`SSH_TTY` when spawning headless `agy -p`.)
- **`signal: killed` / Execution Timed Out (Wall-Clock + Idle Activity Watchdog)**:
  Both `relay ask` and `relay send` enforce two complementary limits:
  - **Wall-clock cap** (`--timeout` / `RELAY_DELIVERY_TIMEOUT`, default `600s` / `10m`): hard upper bound on total turn duration.
  - **Idle activity watchdog** (`--idle-timeout` / `RELAY_IDLE_TIMEOUT`, default `5m`, `0` disables): polls the target session's transcript `.jsonl` and sidecar/subagent writes; active reviews keep running up to `--timeout`, while genuinely stalled agents terminate after `--idle-timeout`.

  Choose `--timeout` based on PR/diff complexity (and ensure the caller's outer shell timeout is >= `--timeout`):
  | Diff / Review Scope | Recommended Flags |
  | :--- | :--- |
  | Small / focused fix (1–3 files, fast unit tests) | Default (`--timeout 10m`, `--idle-timeout 5m`) |
  | Standard PR (multi-file feature/fix, diff-scoped checks) | `--timeout 15m` |
  | Large / cross-module PR or full test / E2E verification | `--timeout 30m` (add `--idle-timeout 10m` if a single test command runs >5m) |

  ```bash
  # Large PR review via relay ask or relay send
  relay ask qoder -w <worktree> --timeout 30m -t review -m "<prompt>"
  relay send <link> --to qoder --timeout 30m -t review -m "<prompt>"
  ```
- **Permission Prompt Blocking**:
  Relay automatically passes non-interactive bypass flags (`--dangerously-skip-permissions` for Qoder/Claude/Antigravity CLI, `--dangerously-bypass-approvals-and-sandbox` for Codex) so automated review tools (`git`, `go test`, `grep`) run without stalling.
