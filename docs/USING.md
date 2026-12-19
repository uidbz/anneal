# Using Anneal

## First run

1. Start your OpenAI-compatible server (Strata): it must answer
   `/v1/models` + `/v1/chat/completions`.
2. (Optional) start the tie triplestore and make sure `~/.config/tie/config.toml`
   points at it — session search + cross-session recall need it; everything
   else runs without it.
3. `anneal -C /path/to/project` (or plain `anneal` from the project directory)
   — the header shows model health, the tie index state, and MCP server status.
   `make install` also adds an `Anneal` desktop launcher through the XDG
   applications directory; from the launcher use **File ▸ Open project…** so
   the instance does not start in your home directory.

Config resolution: `~/.anneal/config.json` (created with defaults on first
run) → env overrides (see `docs/CONFIG.md`). The Settings view edits the
common keys as a form (Appearance, Model, Agent, Learning, Context,
Integrations, Permissions) and keeps **Edit JSON…** for advanced keys; the
bridge also exposes `agent.config()` / `agent.saveConfig(doc)` for scripted
settings UIs.

## GUI tour (hybrid shell)

The `anneal` binary is a plain Fyne shell with scripted panes, laid out like a
small IDE.

- **Activity rail** (far left): Chat, Harness, Activity, Schedules, and
  Settings. The active view gets an accent bar; Settings is pinned to the
  bottom.
- **Sessions sidebar** (left, Ctrl+B): stored sessions grouped by Today /
  Yesterday / Previous 7 days / Older, with a filter box. The current session
  is highlighted; right-click a row to copy its session ID. New sessions use
  the `+` button. The split handle resizes it (180–480 px, remembered).
- **Transcript** (center): "You" turns on raised cards; "Anneal" turns with
  prose, code/table surfaces, and compact tool rows (`✔` done, `✖` failed);
  click a tool row to expand its result. System notices are muted lines with
  `✔ ⚠ ✖` markers. Improve/review progress updates one live `●` line. The
  column is width-capped for readability, and at most 300 blocks are laid out;
  older blocks stay in memory behind a **Show N earlier messages** button.
- **Composer** (bottom): multi-line; **Enter sends**, **Shift+Enter** adds a
  newline, and it grows from 2 to 8 rows. The toolbar has the Build/Plan
  switch, the model (click → Settings), and one primary button that turns
  into **Stop** while a run is going.
- **Approval dock** (above the composer): permission, memory, and skill cards
  with details and buttons. **One card is shown at a time — the oldest, i.e.
  the request the agent is blocked on — so the action row is always visible**;
  the header counts the rest and pages through them (`‹ 2/7 ›`). Long details
  scroll inside the card. Permissions offer **Reject / This session / Always
  allow / Allow once**; Ctrl+Enter allows the oldest card once,
  Ctrl+Shift+Enter always allows it, Esc rejects it. Read-only shell commands
  (ls/cat/grep/sed -n/git status/go env/…) are allowed without a card by
  default (`agent.readonly_bash`); build/test commands still ask.
  The run-state line shows "Waiting for your approval (N)" and each card counts
  how long it has waited. Pending cards survive reconnects and are restored
  when a client attaches (each client receives its own replay).
- **Queue tray** (between the approval dock and the composer): messages sent
  while a task is running, oldest first, with **Run next / Edit / ✕** per row.
  The header reads "Queued (N) — runs after the current task"; after a stop it
  reads "Queue paused — previous run stopped" and offers **Run next / Clear**.
  Every user turn also carries a delivery footer: `sending…` → `queued · N` →
  `picked up · first token after 9.8 s` → `✓ done` / `stopped` / `✗ failed`.
  Queued messages belong to the session they were typed in; switching sessions
  clears them (the text is offered back in the composer).
- **Inspector** (right, Ctrl+J): task checklist with progress count and a
  freshness line ("updated just now"; after 15 tool calls without a `todo`
  update with unfinished items it turns amber: "⚠ may be stale · N tool calls
  since update", and the agent gets a one-time nudge to update it), a context
  meter (amber at 70 %, red at 82 %), token totals, compaction count, session
  ID and **working directory** (both copyable), mode, and whether an
  improvement overlay is active. The working directory is the process cwd:
  where you launched `anneal`, or the `server.work_dir`/process cwd for
  `anneald`; sessions do not store their own cwd.
- **Status bar**: run state and elapsed time on the left; model, index, MCP,
  and token/context chips on the right (the model and MCP chips open Settings;
  the index chip asks before re-indexing).
- **Header**: the session title, the PLAN/BUILD badge, and view actions
  (sidebar/inspector toggles, Improve, overflow menu). The native menu bar
  (File / View / Session / Help) owns the shortcuts.
- **Settings view**: a real form over a draft of `~/.anneal/config.json`
  (Appearance applies live; Save/Revert/Edit JSON; unsaved changes are
  guarded). Some integrations reconnect on restart.
- **Activity view**: journey timeline rows (time, kind badge, readable text)
  and one card per improvement run (outcome, candidates, decisions, library
  entry). Refresh-on-demand; no background model work.
- **Schedules view** (Ctrl+4): durable scheduled tasks with next/last run,
  create/edit form (schedule, timezone, prompt, work dir, session, permission
  mode/rules, delivery targets, timeout), Run now, Pause/Resume, History, and
  Delete. The embedded GUI is management-only; scheduled execution belongs to
  `anneald`. See [SCHEDULING.md](SCHEDULING.md).
- **Harness view**: a fynerisor `CanvasObject` pane below a Go header. Edit
  component files inline (Save), review component and guardrail counts, browse
  the improvement library, read experience, promote with a two-click
  confirmation, and inspect reviewer flags. Refresh asks before discarding
  unsaved edits. The pane only receives a filtered harness/improve event feed
  and never chat deltas or host-window capabilities. Ctrl+R reloads it.

### Slash commands (entry box)

| command | effect |
|---------|--------|
| `/help` | list commands |
| `/new`, `/sessions` | session control |
| `/plan`, `/build` | permission mode |
| `/textsize [120%\|+10%\|1.2\|reset]` | show/change the UI text size |
| `/cwd`, `/pwd` | show the agent's working directory (also in the inspector) |
| `/backend [name\|addr]` | show the attached backend / choose it for the next launch |
| `/skills` | list installed skills |
| `/memory` | show MEMORY.md / USER.md with usage vs caps |
| `/journey` | self-improvement timeline |
| `/activity`, `/runs` | switch to the Activity view |
| `/schedules` | switch to the Schedules view |
| `/index` | rebuild the session search index |
| `/learn` | queue a background-review pass now (runs when idle) |
| `/improve` | one contrastive harness-improvement step for the last task |
| `/harness` | switch to the Harness view |
| `/theme system\|light\|dark` | switch the theme |
| `/quit` | exit |

### Keyboard

| shortcut | effect |
|----------|--------|
| Ctrl+N | new session |
| Ctrl+B | toggle the sessions sidebar |
| Ctrl+J | toggle the inspector |
| Ctrl+M | toggle plan/build mode |
| Ctrl+D | stop the current run (once: after the running step; twice: now) |
| Ctrl+I | improve the harness |
| Ctrl+L | focus the composer |
| Ctrl+R | reload the scripted harness pane |
| Ctrl+, | Settings |
| Ctrl+= / Ctrl+- / Ctrl+0 | text size up / down / reset |
| Ctrl+1/2/3/4/5 | Chat / Harness / Activity / Schedules / Settings |
| Ctrl+Q | quit |
| Enter / Shift+Enter | send (or queue while a run is active) / newline in the composer |
| Ctrl+Enter | allow the oldest pending approval once |
| Ctrl+Shift+Enter | always allow the oldest pending approval |
| Esc (composer) | reject the oldest pending approval |

For UI smoke tests without typing, `anneal -send "task" -quit-after-run` fills
the composer, submits it, and exits after the run finishes.

### Code intelligence (gortex)

When the `gortex` binary is installed and `mcp.auto_detect` is on, anneal
registers its read-only localization tools (`explore`, `batch_symbols`,
`find_implementations`, …). gortex only answers for **tracked** repositories:
if the project directory is not tracked, those tools are left out for that
run (fewer prompt tokens, no failing calls) and a **"Code intelligence off"**
card offers **Track this project** (runs `gortex track <cwd>`).

If a gortex call still fails with `repository not tracked`, the error carries
the fix (pass `path=`/`repo=` for a tracked repo, or use Grep/Glob) and a
repeated identical failure adds "do not retry this call unchanged" to the
result. The upstream request for a structured error is
[zzet/gortex#1237](https://github.com/zzet/gortex/issues/1237).

### Search and retry guards

The harness runs these guards in addition to the permission rules:

- **Repeated failing shape.** A failed `Grep` or `Bash` call gets a warning in
  the tool result. After two failures with the same shape (for Grep: same
  path/glob/type filters, even with a different pattern; for Bash: the same
  command family), the next call with that shape is blocked before execution.
  **Bash search shapes** (`ls … | grep …` / `ls … | rg …` pipelines, `find`,
  `grep`, `rg`, `fd`, `tree`, `ls -R`) are one-strike: after the first failure,
  the next same-shape shell search is blocked and the model is told to switch
  to `Grep`, `Glob`, or `ListDirectory` with a path/filter, or ask the user for
  a hint. Plain `ls` and compound `ls | sort; diff` commands are not treated
  as shell searches and get their own per-invocation shape; when one is
  blocked, the result tells the model to switch to `ListDirectory`,
  `Grep`/`Read` instead of rephrasing the pipeline. The first blocked attempt
  returns the block message; retrying the same blocked shape again aborts the
  run with an error instead of looping.
- **Static successful output.** Two successful Bash calls with the same command
  and byte-identical output add a "result is static; move on to the next
  blocker" warning to the second result. The next call with that command is
  blocked before execution; a changed output or a failure resets the check.
- **Bounded searches.** Filesystem-wide scans such as `find /`, `grep -r /`,
  `Grep`/`Glob`/`ListDirectory` on `/` or high-level trees (`/home`, `/go/src`,
  ...) are rejected before permission or execution. Broad searches outside the
  working directory are budgeted to three per run; after that the model is
  told to ask the user for a scope hint. A search taking more than five seconds
  adds a reminder to narrow the next one or ask.

The system prompt also tells the model to start from the project or a named
path, never scan `/` or whole home/source trees, and ask for a hint after a
search misses, returns incomplete, or runs slowly.

### Stopping and continuing

- **Stop is graceful** (Ctrl+D or the Stop button): the tool that is running
  finishes, no new one starts, and the status line says "Stopping after this
  step…". Press Stop again to force an immediate cancel (for a wedged tool or
  a hung model stream).
- **Turn budget** (`agent.turn_budget_s`, default 30 min of active time;
  approval waits are excluded). At 80 % the agent is told to checkpoint; at
  100 % it gets one final, tool-free call to write a hand-off summary instead
  of dying mid-write.
- If a turn stops anyway (time limit, provider error, step limit), the
  transcript shows **"Turn stopped"** with what completed, what was not run
  and what is unknown, plus **Continue** and **Details**. Continue resumes from
  the recorded history — completed tools are not re-run. The same markers are
  replayed when you reopen the session.
- A cancelled Write/Edit keeps its composed content under
  `~/.anneal/recovery/<session>/`; the tool error points at the file so the
  next turn re-applies it instead of regenerating a large file. Stashes are
  pruned after 7 days.

### Sending while a task runs

Press Enter while the agent is working and the message is **queued**, not
dropped: it appears in the queue tray and in the transcript with a `queued`
footer. When the run finishes cleanly the next message starts automatically
(`run.started` carries its id and text, so every attached client renders the
same turn). **Run next** moves a message to the front; **Edit** puts it back in
the composer and removes it from the queue.

A **stop or a failed run pauses the queue** instead of sending anything behind
your back; the tray then offers Run next / Clear. Switching sessions clears the
queue (the tray notes "cleared — not sent" and the text is put back in the
composer). Headless one-shot runs are never busy, so they are unaffected; the
remote protocol exposes the same queue (`queue.list/cancel/clear/resume/promote`).

## Deployment & tenancy (recommended usage pattern)

Anneal's unit of isolation is the **instance**: one backend process == one
environment == one project (or one user's workspace). Scoping is achieved by
*which instance/mount you connect to*, never by switching projects inside a
running backend. There is deliberately no `/cd`: the permission jail, saved
grants, project skills, and audit trail are all anchored to the instance's
work dir, and moving them at runtime would weaken the isolation that makes
the container model safe.

**"One backend per project" does not mean one project at a time.** Run as many
instances as you need side by side — one window or terminal per project — and
switch between them instead of switching projects inside one. When a task in
project A needs a change in project B, either approve outside-project access
from A or hand the work to B's instance; both patterns, with recipes and
trade-offs, are in **[PROJECTS.md](PROJECTS.md)**.

Three tiers, simplest first:

1. **Local, single project** — run `anneal` from the project directory. The
   core is embedded in the GUI process; state lives in `~/.anneal`. Fine for
   solo work on one project at a time.
2. **Container per scope (the main way)** — one bind mount + one `anneald`
   container per project/user (see [CONTAINERS.md](CONTAINERS.md)). Idle
   auto-shutdown (`ANNEAL_IDLE_TIMEOUT_S`) makes each instance near-free;
   history persists in the mount. Switching projects = starting/attaching a
   different instance.
3. **One frontend, many backends** — the GUI can attach to a remote
   `anneald` instead of embedding a core:

   ```sh
   anneal -server 127.0.0.1:7777            # ANNEAL_AUTH_TOKEN in env
   anneal -server unix:/anneal/state/anneal.sock
   ```

   Everything (sessions, permissions, harness, learning loop) then lives on
   the backend; the GUI is a thin client over the same wire protocol the
   headless CLI uses. Register several backends in `config.json` under
   `ui.backends` and switch between them with the status-bar backend chip or
   `/backend`:

   ```json
   "ui": {
     "backends": [
       {"name": "local"},
       {"name": "proj-a", "addr": "127.0.0.1:7777", "token_env": "ANNEAL_AUTH_TOKEN"},
       {"name": "proj-b", "addr": "unix:/home/me/anneal-env/b/state/anneal.sock"}
     ]
   }
   ```

   `"name": "local"` means the embedded core. The inspector shows the
   connected backend's work dir, so you always know which project you are
   touching. If `anneald` restarts, the GUI reconnects with backoff, reloads
   the session list/config, and lets the server replay the open session and
   pending permission cards.

**Project-switch recipe (containers):** keep one env directory per project
(`~/anneal-env/<proj>/{state,work}`) and a launcher:

```sh
anneal-up() {
  local proj=$1
  docker run -d --rm --name "anneal-$proj" \
    -e ANNEAL_AUTH_TOKEN="$(cat ~/anneal-env/$proj/token)" \
    -e ANNEAL_LISTEN=127.0.0.1:7777 \
    -e ANNEAL_IDLE_TIMEOUT_S=900 \
    -v "$HOME/anneal-env/$proj:/anneal" \
    -p 127.0.0.1:7777:7777 anneal:dev
}
```

…then `anneal -server 127.0.0.1:7777` (or switch backends in the GUI). One
host port per running instance; idle containers exit themselves, so several
projects can share a port over time.

## Headless (`anneal-headless`)

Same core — same sessions, memory/skills/review, tie index, MCP.

```sh
anneal-headless -p "fix the flaky test in ./internal/x"   # one-shot, exit 0/1
anneal-headless -i                                       # REPL
anneal-headless -json -p "…"                             # JSONL event stream
anneal-headless --session 20261025-… -p "continue"       # resume a session
anneal-headless -p "…" -learn                            # review pass after
```

| flag | meaning |
|------|--------|
| `-p TASK` | one-shot task |
| `-i` | REPL (`/new`, `/interrupt`, `/improve`, `/harness [list|promote <id>]`, `/quit`) |
| `-k N` | improve recursion depth with `-improve` (default from config) |
| `-improve-mode` | `sequential` (default) or `parallel` |
| `-json` | emit every GUI event as a JSONL line (machine-readable) |
| `-v` | log every event to stderr |
| `-session ID` / `--new` | resume / fresh session (default: resume most recent) |
| `-yolo` | bypass permission mode entirely |
| `-allow a,b,*` | auto-answer permission prompts by action or tool name (anything not allowed → denied) |
| `-learn` | run the self-improvement review after the task |

Exit codes: `0` ok · `1` run error · `124` timeout · `130` interrupted.
SIGINT interrupts a running task; a second SIGINT exits.

CI-ish example:

```sh
cd repo && anneal-headless -allow Read,Glob,Grep,Bash -json -p "run tests" \
  | jq -r 'select(.type=="run.finished") | .text'
```

## The learning loop in practice

- The agent saves **memory** when you correct it or state preferences
  (`write_approval` config decides direct vs approval cards). Recall: check
  `/memory`.
- Ask for a skill explicitly — *"save that as a skill"* — or it offers one
  after a non-trivial workflow it expects to repeat (`skill_manage`).
  `/skills` lists them; next sessions load them automatically (catalog +
  `Skill` tool).
- **Cross-session recall**: just ask *"what did we do about X last week?"* —
  the model uses `session_search` (tie). `/index` after restoring backups or
  if `index: offline` at boot.
- **Background review** runs automatically after you stop working
  (idle ≥ `review.idle_settle_s`); watch 🧠 lines, check `/journey`, force a
  pass with `/learn`.
- **Harness improvement** (`/improve`, or `-improve` in headless): after a
  task, two scoped editors propose harness edits, each candidate is replayed
  in a sandbox and behaviorally contrasted, and a composer merges only the
  evidence-supported changes. The successor applies to **this session only**
  (overlay); nothing global changes. Evidence-backed steps land in the
  improvement library (Harness view); making one permanent is your explicit
  call: two-click **promote** in the pane, or `/harness promote <id>` in the
  headless REPL (with backups). Full records: `~/.anneal/improvements/`.
  The background reviewer feeds the loop too: recurring work-style
  deficiencies it observes get queued via `harness_flag`
  (`~/.anneal/harness-queue.json`) and the next `/improve` consumes them as
  hints — evidence still decides.
- **Harness pane**: edits to prose components take effect next run; guardrail
  `deny:/ask:/allow:` rule lines need a restart.

## Scripting the UI

- **Agent-side `script` tool:** when the agent needs data glue — parse
  session JSONL, reshape CSV, tabulate harness files — it runs a Risor v2
  script in a sandboxed in-process VM (json/csv/strings/filepath/time +
  confined fs; no commands, no network). You see an approval card like
  any write-capable tool. Details: `docs/CONFIG.md` §`script`.
- **Panes (product):** `ANNEAL_PANE_DIR=/path/to/panes ./bin/anneal` loads
  `harness.risor` from that directory instead of the embedded copy. Compile
  with `anneal -check-ui`. A pane receives a restricted `agent` global
  (harness/library/flags/improve only) plus a filtered event feed, and is
  hosted by `gui.NewCanvasObject`.
- **Full-window script UI (e2e/custom hacking):**
  `ANNEAL_UI_DIR=/path/to/ui ./bin/anneal -script-ui` runs `main.risor` with
  the full `agent` bridge API. Compile with
  `ANNEAL_UI_DIR=… ./bin/anneal -check-script-ui`. This is the driver mode
  used by the e2e gates; there is no embedded full UI anymore.

Language gotchas (no `for`, `} else {` hugging, all event keys always present,
etc.) are listed in `docs/PLAN.md` §7 and the fynerisor skill notes.
