# Changelog

All notable changes to this project are documented in this file, following the [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) format.

## [Unreleased]

### Interception

#### Added

- **New built-in interception rule "delete-type endpoint path"**: the built-in HTTP destructive rules only recognized the DELETE **method** (`curl -X DELETE`, `requests.delete(`, `method:'DELETE'`), and the path rules only listed `/clear /wipe /flush /purge /truncate /drop /destroy /factory-reset /reset-all`, while most applications expose deletion through GET/POST, so calls such as `curl 'http://t/api/user/delete?id=1'` matched no built-in rule and really deleted target data. A `deny` rule now covers `/delete /del /remove /unlink /erase /destroy` (suffixed forms such as `/deleteAll`, `/delete_user`, `/delete-user` are allowed to match). The verb must be followed by a separator, so `/delivery`, `/details`, `/delta` and `/delegate` are not blocked by mistake. The rule has its own seed marker, so **existing instances also receive it after upgrading**; like other built-in rules it can be disabled or deleted under "System → Command Interception".
### Finding notifications

#### Added

- **Findings can be pushed to IM**: a new "System → Notifications" page pushes scan findings to six channels: **DingTalk, Feishu, WeCom, generic webhook, Telegram and email**. Any number of bot instances of the same type can be configured (for example one DingTalk bot for the incident response group and another for daily reports), each with its own enable switch, rate limit and filter rules.
- **Realtime and digest push modes**: realtime sends one message per match; digest merges a batch of findings into one message per global period (30 minutes by default), opening with "M new findings in the last N minutes" and the severity distribution so you can tell at a glance whether immediate action is needed. For "critical in realtime, the rest as digest", create two channels and configure each; the policy is not hardcoded.
- **Filter rules on four dimensions**: minimum severity, task / asset scope, vulnerability class include and exclude keywords (exclude wins), and whether to receive triage status changes (off by default, since most people mean new findings by "push", not a status log). Single messages carry a "View details" button linking to the finding; the address comes from the global "back link address" setting and no button is added when it is empty.
- **Delivery history and manual resend**: the notifications page lists state, attempts, failure reason and channel of every delivery, filterable by channel and state; failed items can be resent with one click (a resend resets the retry count, since clicking it means the cause has been dealt with).
- **Channel credentials are masked**: webhook addresses, signing keys, Bot Tokens, SMTP passwords and so on are declared by each channel (`SecretKeys()`); the API only returns a masked value with a tail hint. Submitting it unchanged means "keep", and clearing the field deletes it.

#### Fixed

> This section records the conclusions of a security audit done after the first version of the feature. Each item was reproduced first, then fixed, then covered by a regression test.

- **Fixed masking being bypassed by "change the target address, keep the credentials" (critical)**: masking exists so that credentials are never returned to the browser, but target address and credentials are separate fields, and config merging keeps the stored value of every unmentioned key. So **changing only the address and saying nothing about credentials** made the server send the real stored credentials to any address: the generic webhook's `Authorization` header, Telegram's Bot Token (part of the request path) and the email channel's SMTP password (handed to the peer after STARTTLS) all leaked, silently and without needing redirects. This was verified in practice and reproduced on all four channels. The rule is now: **whenever the target address changes, the caller must state every credential field explicitly** (give a new value, or explicitly leave it empty to mean it is no longer needed). Sending the masked value back means "reuse the old credential", which is exactly the attack shape, so it is rejected too. Automatically dropping credentials was deliberately not chosen: for optional credential fields (such as `headers`) that would mean "authentication silently disappeared while the API returned success", harder to troubleshoot than an error.
- **Fixed markdown channels not escaping untrusted content**: the DingTalk, WeCom and Feishu channels did no escaping at all (Telegram and email did). Finding titles and summaries come from model output (the model reads the target's responses), and an asset `url` is a full URL from scanning, including a query string the target controls. A finding titled `SQL injection at login\n[Urgent: click to verify your account](http://attacker.tld)` would render as a **clickable external link** in a security engineer's DingTalk/Feishu; `![](http://attacker.tld/beacon)` would be fetched by the client on rendering, reporting that the finding had been seen and leaking the reader's IP. Content is now collapsed to one line and markdown metacharacters are escaped. A related design error was also fixed: escaping must happen at each rendering exit, not inside the title function shared by four contexts (markdown escapes leaking into Telegram's HTML leave visible backslashes).
- **Fixed the SSRF surface of delivery addresses**: only the scheme and host used to be checked, so `169.254.169.254` (cloud metadata, which can expose instance credentials), loopback and intranet addresses were all deliverable; and on failure the first 200 bytes of the response body went into `last_error` and were returned by the delivery history API, a half-blind read primitive (the first 200 bytes of any intranet HTTP endpoint's response). The guard now sits at the **dial stage** (not only at config save time), which is where it really takes effect and also covers DNS rebinding and same-host redirects, and cross-host redirects are refused (these providers keep credentials in the URL, so following a redirect hands them to its target). Loopback and link-local addresses require `ARTEX_NOTIFY_ALLOW_LOCAL=1` (a local SMTP relay is a legitimate setup, so no blanket ban); **RFC1918 private networks are deliberately allowed**, since self-hosted Mattermost / SMTP relays on the intranet are common and blocking them would break normal deployments.
- **Fixed push credentials leaking through error messages**: on a failed delivery, the `*url.Error` returned by `http.Client.Do` prints the **full URL** into the error text, and DingTalk's `access_token`, WeCom's `key`, Feishu's hook id and Telegram's `/bot<token>/` are all **in the URL**. The string flowed into four exits: stored in plain text in `notification_deliveries.last_error`, returned as is by the delivery history API (bypassing the channel config mask), written to server logs, and returned to the frontend by the test-send endpoint. Errors are now redacted to `scheme://host` plus the underlying cause (enough to diagnose DNS / connectivity / certificate problems), dropping path and query. The error text of address validation itself (`url.Parse` failure) also carried the full address and is handled the same way; **the previous round fixed only the former and missed the latter, and its regression cases all took the scheme branch without ever covering the parse failure path, a false guarantee**. Cases that really cover that branch have been added.
- **Fixed silent loss when a truncated digest marked the whole batch delivered**: channels have length limits (WeCom's 4096 bytes is the tightest); a batch that did not fit was truncated, and after a successful send every delivery was marked delivered. The cut-off items were **neither in the message nor in the failed list**, the history showed success, and the findings were gone. Digests are now packed by **whole items**: only those in the message are marked delivered, the rest return to the queue, and the header says truthfully "this message shows the first N, the remaining M follow in the next message". Deferred items **do not consume retries** (the optimistic +1 on claim is subtracted again), otherwise a backlog of 500 would fail the tail items by the third segment although they never had any error.
- **Fixed a typo in the minimum severity silently disabling the filter**: with a typo such as `min_severity: hgih`, the unknown level ranks 0 and the test degrades to `rank >= 0`, always true. The user believed the channel was limited to high severity while everything was pushed to the group, indistinguishable in the UI from a correct config. Values are now validated on write and the error lists the allowed ones (reading stays lenient: a bad stored value does not make the channel unreadable).
- **Fixed `rate_per_min = 0` (unlimited) being unreachable**: docs, UI hints and the token bucket all read 0 as "unlimited", but the write layer had `if RatePerMin <= 0 { use default }` and silently changed an explicit 0 to 20 (DingTalk/WeCom/Telegram) or 100 (Feishu). Operators believed the limit was lifted while still being throttled, with no hint. Only the request body can express the difference between "unspecified" and "explicit 0", so the default is now filled in at the API layer when the field is absent.
- **Fixed digest channels bypassing the token bucket entirely**: `allow` was deducted by `takeTokens` but never used, so `rate_per_min` had no effect in digest mode. The number claimed is now bound by both the round's quota and the memory limit.
- **Fixed failure handling judged by the batch's highest attempt count, dragging new deliveries down with old ones**: items in a batch have different attempt counts, so one old delivery already retried twice would push brand new ones into failed, losing new findings permanently without a single retry, the opposite of the intent. Each item is now decided on its own: permanent failures are final, exhausted ones are final, the rest are rescheduled on their own backoff step.
- **Fixed deliveries with an unparseable snapshot being silently marked successful in a digest batch**: rendering skipped them (without sinking the batch), and then marking the whole batch delivered counted them as successful. They are now explicitly failed with a reason, visible in the delivery history.
- **Fixed a channel's per-round delivery count possibly exceeding the lease**: the lease is 3 minutes; if one round's serial deliveries could take longer in the worst case, another instance would reclaim expired rows, resending them and incrementing attempts twice. The per-round cap is now derived from "lease / per-request timeout", with an assertion fixing the relation of the three constants (writing it immediately showed that the old value 6 filled the lease exactly with zero margin; it is now 5).
- **Fixed Telegram truncation possibly cutting HTML entities**: truncation avoided half tags but not fragments of entities such as `&amp`, which a parser may reject along with the **whole** message, too high a price given that oversized digests are common. Both unclosed tags and entity fragments are now avoided.
- **Fixed the email channel judging temporary SMTP failures as permanent**: SMTP 4xx (such as greylisting `450`) is a temporary rejection and the proper response is to retry later, but all were judged permanent, so a greylisting mail server made **every** push fail on the first attempt, exactly where automatic retry helps most. The first digit of the reply code now decides: 4xx retryable, 5xx permanent, and retryable when no code is available.
- **Fixed the mask literal really being stored when a nested structure was submitted**: object fields such as `webhook.headers` can only be masked or submitted as a whole; a mask sentinel inside the object cannot express "keep" and would be stored as a real value, making later authentication fail silently. Such submissions are now rejected.

#### Design notes

- **The finding write transaction performs only one blind INSERT**: `notification_events` is written by `RecordFindingTx` in the **same transaction**, so a commit guarantees "finding stored" and "push task exists" atomically. The INSERT deliberately reads no channel table and runs no user filter rules, otherwise a misconfigured filter could poison or even abort the transaction and keep a high severity finding out of the database. To isolate failure to this one statement (in PostgreSQL any failing statement voids the whole transaction, even `COMMIT` fails), it is wrapped in a `SAVEPOINT`; on failure it only logs and the finding write is unaffected.
- **Deliveries are claimed with a lease, not a long transaction**: after claiming with `FOR UPDATE SKIP LOCKED`, rows are set to `sending` and `next_attempt_at` is pushed into the future as a lease; the network delivery happens after commit, so no database lock is held. `sending` rows left by a crashed process are reclaimed after the lease expires, self-healing without endless retries.
- **Rate limiting does not consume the retry budget**: the engine first computes from the channel's token bucket how many it may send this round and then claims that many. The reverse order (claim then discard) would count an attempt for blocked deliveries and burn the budget of three on pure waiting. Exceeding the limit loses no messages, it only postpones them to the next tick.

### Test infrastructure

#### Fixed

- **Fixed permanent asset leftovers caused by the cleanup order of the company ICP ownership case**: its cleanup was registered with `t.Cleanup`, but the connection was closed with `defer d.Close()`. `defer` runs when the function returns and `t.Cleanup` after it, so all cleanup statements hit a **closed connection**, errors were discarded by `_, _ =`, and test assets and companies stayed in the database. The case tags assets with `MAX(companies.id)+1` as a fake TaskID, and once that collides with another case's task id, the case asserting "exactly N assets" fails mysteriously and is very hard to trace. Closing the connection now also uses `t.Cleanup`, registered first (LIFO, so cleanup runs before it), and cleanup failures are surfaced instead of swallowed. The same pattern (`defer d.Close()` + writes in `t.Cleanup`) exists in a dozen more places in package `db`; only the one proven to trigger was fixed.

### Traffic

#### Added

- **"Clear all" in the traffic list**: deletes all traffic records at once, ignoring the current filters, and also removes historical host directories the index no longer records. A full compaction (`optimize` + `VACUUM` + `wal_checkpoint(TRUNCATE)`) follows to return the index's disk space to the system, and the amount actually freed is reported. Traffic evidence bound to findings lives in a separate evidence store and is not affected. `VACUUM` on an empty database is nearly free, so this is also **how existing instances convert the index database to incremental vacuum**: after clearing once, routine per-host deletion reclaims space by itself.

#### Fixed

- **Fixed disk space not being released after deleting traffic**: deletion only made data invisible while the space stayed in the index file. SQLite puts the pages of deleted rows on the freelist, the index database was created without `auto_vacuum` so the file never shrank, and `ex_fts` is a `contentless_delete` full-text index where `DELETE` only writes tombstones without reclaiming postings, which accumulate until merged, so deleting traffic made the index bigger. Since bodies under 256KB are all inlined in this database and the trigram index is about twice the body size, instances with heavy capture held several times the disk for long-deleted traffic (measured: 6MB of bodies captured → 16MB index, still 16MB after deleting everything). New index databases now enable `auto_vacuum=incremental`, and after each delete commits, "full-text incremental merge + `incremental_vacuum` + `wal_checkpoint(TRUNCATE)`" runs in chunks in the background, gradually returning space to the OS (104KB after deletion in the same scenario). Reclaiming releases the write lock between chunks so traffic recording is not blocked; it yields immediately on process exit and resumes at the next delete.

> Upgrade note: `auto_vacuum` can only be set when a database is created, so **the index database of existing instances stays in the old mode**, where `incremental_vacuum` is a no-op; a line is printed at startup. After upgrading, tombstone growth in such databases has already stopped (full-text merging still runs), and the space already occupied is reclaimed by using "Clear all" in the traffic list once, which converts the database to incremental vacuum so that routine deletion works from then on.

### LLM

#### Fixed

- **Fixed the custom session header not applying on "one-shot LLM call" paths**: the header value is the session id on the request context, which agentcore only sets when a transcript store is attached. Goal decomposition (round 0) and cold node compaction (the §4 body call) are one-shot calls without a store, so there was no session id and the gateway did not get the header. On endpoints such as opencode zen, which return 400 MissingSessionID without `x-opencode-session`, this showed as "round 0 goal decomposition fails with 400 while later planner rounds work", and compaction failures left only one log line, very hard to correlate. Both paths now attach a session id stable per exploration (`exp<N>-goals` / `exp<N>-compactor`): the header is sent, and llmrec can attribute the token usage of both paths to the right exploration (previously not recorded at all).

### Findings

#### Fixed

- **Fixed the asset list of the "by asset" view not scrolling when it overflows**: the asset tree on the left was already wrapped in a scroll container, but the outer card only had `max-height` without a definite height, so the scroll viewport could not resolve `height:100%` (percentage heights do not apply when only `max-height` is set and `height` is `auto`), and with many assets the list either burst the card or was cut off without scrolling. The height limit is now applied directly to the tree's native scroll container (`overflow-y-auto` + `max-h`, adapting to the window height): the card shrinks with few assets and caps with a scrollbar with many.

## [0.3.14] - 2026-09-24

### Task list

#### Added

- **New "Findings" column in the task list**: shows counts per severity (critical / high / medium / low), with non-zero levels coloured by severity, showing the size and distribution of each task's findings at a glance.

#### Changed

- **Narrower "Description / Goal" columns**: long content is ellipsized and shown in full on hover, so long text takes less horizontal space.

### Exploration graph and planning overview

#### Changed

- **Leaner planning overview (graph_overview) with a cap on each list**: recent facts, finished intents, pending intents, cold zone summaries and confirmed finding details now show "the latest window + counts", with the rest queried on demand, significantly reducing LLM context per round and avoiding context bloat in long tasks (the cold zone of the related task overview is capped too).

#### Fixed

- **Removed the duplicate reverse edges between digest and finding in the exploration graph after folding cold nodes**.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.13] - 2026-09-19

### Asset interception

#### Added

- **Global asset interception rules (blacklist)**: exact and fuzzy domain / IP / URL matching and CIDR ranges, with create, edit, delete and enable/disable, managed under "System → Asset Interception"; government (`.gov` / `.gov.cn`) and education (`.edu` / `.edu.cn`) sites are fuzzy-blocked by default.
- **Asset interception wired into execution**: the Agent checks target assets before issuing intents (`add_intent`) and inserting assets (`insert_assets`); matching intents are not issued, matching assets are not inserted, and the asset and reason are returned to the Agent.
- **Task-level block / allow (whitelist) rules**: independent of global rules and effective only for the task, evaluated "block first, then allow": a block match forbids; with no block match, if allow rules exist and none matches the result is "not allowed to test"; without allow rules the whitelist is off. They can be entered when creating a task and edited, added, removed or toggled in the task detail "Overview".
- **Task templates support a preset category and task-level block/allow rules**: a template can store a category and a set of rules, which are carried into the new task form when applied.

### Operation review

#### Fixed

- **Tighter output protocol for the model judge, reducing false approvals caused by truncation**: the limit of the verdict comment was lowered from 500 to 120 Chinese characters and "output JSON only, no preamble or code block" is enforced, so verdicts are not truncated by `MaxTokens` into unparseable output and then allowed under the model failure policy (fail-open).

### Task archive

#### Fixed

- **Symlinks are skipped instead of failing the whole archive**: the archive format supports only regular files and directories end to end, and any symlink in the working directory used to fail the whole task archive; it is now skipped and logged while other files are archived normally (links are not followed and the tree is not left).

### Accounts and compliance

#### Added

- **A "Terms of use and disclaimer" dialog before login**: it must be accepted to log in.

### Licensing and dependencies

#### Changed

- **The project adopts the AGPL-3.0 license**, with the license and disclaimer notes in the README improved.
- **Upgraded norma to v0.4.1**.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.12] - 2026-09-17

### Exploration broadcast board

#### Added

- **"Exploration broadcast board" on the task detail page** (#144): a timeline of the task's exploration nodes (origin/goal/intent/fact/finding/hint/digest) with type filters, keyword search, ascending/descending order, pagination and auto refresh. The "newest first, first page" position is live and refreshes each round; elsewhere it only counts unread items without disturbing reading, and "N new broadcasts · back to latest" returns in one click. Items are grouped by day, so paging through long tasks still shows which day something happened.
- **Each board row shows the node id** (#145), to match it against the exploration graph and locate the node.
- **Expanding a board node shows upstream, downstream and anchored assets** (#147): the node's upstream (came from) / downstream (produced) relations, with a card of the related node on hover (type/state/source/time/summary/payload excerpt), plus the assets anchored to the node (type label + recognizable text). The data comes with the board page, so expanding makes no extra request.
- **Board search can filter by node id** (#150): besides "content / source", the search box now matches node ids; entering a number or the "#41" form shown in the UI locates the node.

### Intent management

#### Added

- **Intent deletion supports "soft delete / hard delete"** (#149): unclaimed, running and paused intents can be deleted with a required reason; the mode is chosen in the confirmation dialog.
  - **Soft delete (default)**: the intent is set to "deleted" with the reason in its own field, keeping the node, all its outputs and lineage.
  - **Hard delete**: physically removes the intent and the exclusive descendants "supported only by it" (cascading along output / intent chains to the leaves) to avoid orphan data; the deleted intent's token usage is archived under its original date; shared nodes (referenced by other intents), goals and task root facts are always kept, and the dialog shows the estimated number of affected nodes.

  Both modes notify the planner "this intent was deleted by the user + reason" so it replans.

### Operation review

#### Added

- **Approval records can be filtered by status and decision source** (#139) to locate records quickly.

#### Fixed

- **Pending approval requests load independently of history pagination** (#133): they are no longer affected by history paging and stay fully visible while browsing history.

### Agent

#### Changed

- **Worker role description now uses generic cybersecurity platform wording** (#138).

#### Fixed

- **Fixed cold node compaction never triggering**: the per-task planner now has the Compactor wired in; cold-digest compaction never ran before because it was not connected.

### Chat

#### Added

- **Chat supports @ references to several record types with scroll pagination** (#135): several kinds of records can be referenced with @, and candidates load as you scroll.

#### Fixed

- **Long message bubbles stay inside the conversation panel** (#137).
- **Fixed "missing uploaded file" when uploading before a new conversation was created**: the Composer's file picker now snapshots the `FileList` into an array before clearing the input and calling back; in draft state the conversation has to be created asynchronously first, and by the time execution resumed the `FileList` bound to the input had been cleared, so the upload lacked the file field and the backend returned 400.

### Traffic

#### Fixed

- **The traffic recording proxy listens only on 127.0.0.1 by default** (#129, #130), so the default config does not expose an open proxy on other interfaces.

### Web

#### Fixed

- **Fixed the global header missing on the task list page of the static export**.
- **Added the related-traffic mock for the demo finding detail page, fixing a blank screen**.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)
- [@RuoJi6](https://github.com/RuoJi6)
- [@dingpotian](https://github.com/dingpotian)

## [0.3.11] - 2026-09-15

### Operation review

#### Added

- **Approval records can locate their source** (#125): clicking a record's "Source" jumps back to the tool execution that triggered the approval: the original full session opens, pages load automatically up to the target, the command and result expand in place and are centred and highlighted in the scroll area, with surrounding messages readable; automatic scroll correction stops when the user scrolls. Across normal conversations, task Workers, planner and main Agent segmented sessions, the location is exact through the persisted `tool_use_id` and task mapping (with a new scoped call id index); missing, duplicated or ambiguous links are reported explicitly instead of jumping to another execution. A clear message is shown when the session was deleted, the task archived or the record missing.
- **Approval records support pagination** (#115).

#### Changed

- **Leaner model review input** (#124, #125): the input of the model review (the LLM judge after no rule matched) is now a versioned JSON of "this complete tool call + an explicitly selected short background + the local working directory". Background only takes real user messages (the current user message of chat / task main Agent); Workers no longer attach the intent summary and drop background inherited from the parent Agent; planner and auto-triggered sessions do not fabricate user messages. Task description, goals, operating constraints, global exploration state, past calls and the full Worker intent are no longer attached; they are still used for Agent execution and separate session audits as before, just not in operation review. All verdicts must output JSON `decision`/`comment`, and the comment must contain "actual operation, consequences on success, rule matched"; instructions in arguments or background cannot change the review policy. The input snapshot actually sent to the model is saved with a fingerprint; old snapshots are kept with a version label and old inputs are not reconstructed from current data.

#### Fixed

- **A model verdict wrapped in a code block is no longer silently allowed** (#126): verdict JSON wrapped in ``` fences used to fail parsing and be silently allowed by the model failure policy; the fences are now stripped before parsing, and the configured failure policy applies only if parsing still fails.

### Agent

#### Added

- **Experimental noa context compaction** (norma upgraded to v0.4.0): an experimental switch in system settings, off by default. When on, noa (model-driven context compaction) takes over compaction for the four Agent kinds (main Agent, planner, Worker, chat) instead of the built-in one; original content is archived persistently under `<workDir>/noa/<session id>/` (not scattered across task directories), one globally unique directory per session id. If wiring fails it falls back to built-in compaction without interrupting real tasks; the switch is read once per run, so toggling affects only runs started afterwards.

#### Fixed

- **Exploration graph tools refuse instead of crashing on nil without a task context**: calling them outside a task returns a clear error instead of crashing on a nil store dereference.

### MCP

#### Added

- **Support for legacy SSE MCP servers** (#117): compatible with MCP servers that only offer the old SSE transport.

### Traffic

#### Fixed

- **Traffic search matches recorded hosts with port awareness** (#114): `traffic_search` host matching includes the port, so records of the same host on different ports no longer mix.
- **A failed `traffic_search` description migration no longer interrupts later reporter migrations**: each migration failure is isolated.

### Web

#### Changed

- **Divider between retest finding options** (#122), for clearer visuals.

#### Fixed

- **Fixed the whole demo task detail page crashing**: in mock mode the "Sessions" tab fetched `GET /api/tasks/<id>/side-questions` (side question history), but the mock handler had no such route, and the read fallback returned `[]` ("a path ending in s is a collection"), so `data.items` was `undefined` and the side hook's `merge()` threw `TypeError: t is not iterable` while iterating it. The exception happened inside a `setItems` updater, was rethrown by React in the render phase where the caller's `catch` could not reach it, and the error boundary showed "This page couldn't load". The mock handler now returns an explicit empty side history, and `sideAPI.history` also normalizes the response (non-array `items` becomes `[]`) as defense in depth.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)
- [@RuoJi6](https://github.com/RuoJi6)

## [0.3.10] - 2026-09-13

### Network

#### Added

- **New official DeepSeek source for web search**: it reuses the currently active LLM config. It differs from the other three sources: DeepSeek has no search API to call directly, search exists only inside its Anthropic compatible API (the `web_search_20250305` server tool), executed by DeepSeek's servers. So it **only supports the official DeepSeek endpoint + the anthropic protocol** (OpenAI protocol endpoints reject server tools), every search **costs one extra model call**, the request **does not go through the search egress proxy** and **is not recorded in traffic**, and the results are **titles and links only** (no summaries; WebFetch fetches the content when needed). The settings page explains these limits but **does not enforce them**; the user confirms they are met, and the "Test search" button runs a real check.

### Agent

#### Added

- **Workers can look back across work**: new `search_all_worker_traces` (search all work executions of the task by keyword without knowing an intent_id) and `get_worker_trace` (list the steps of one work, search within it, fetch full content by step_id), to reuse observations another work saw but did not write into facts and avoid repeated effort.
- **`node_detail` handed to workers**: with the look-back tools, a worker that has an intent_id / node id can read the node's full detail.
- **Planning rounds triggered by `add_hint` are announced explicitly**: a new hint used to be folded into the overview for the planner to discover; now one `add_hint` records a trigger "N new strategic hints were added: …" for the planner (a batch counts once, no flooding), so the planner is told the round was triggered by new hints and sees them directly.

#### Changed

- **The overview prompt now has a "looser" tone**: it encourages divergent exploration and timely reporting of cross-intent leads rather than converging early.
- **Leaner worker boundary wording**: a first block does not mean the matter is exhausted; try every bypass within the intent before concluding.
- `insert_assets` drops the per-asset `related` argument: its only effect was deciding whether to add the asset to the task scope, the value was not stored (registering the same asset again voided it, and the UI could not show who was judged unrelated), so it only made the model decide something that did not persist.
- **The task scope (`task_scope`) is no longer affected by the asset coverage switch**: the automatic scope insertion of `insert_assets` (`source='auto'`) runs whether coverage is on or off, and `add_task_scope` is always offered to the planner / in-task main Agent / goal decomposition Agent. Scope is the task's authorization boundary and the filter base for asset queries; the coverage switch only decides whether it is used as a denominator, not whether the scope accumulates. Turning coverage off used to disable both the `auto`/`agent` write paths, leaving only manually added rows. `list_untested_assets` is still hidden with coverage off (it is a pure coverage view).

#### Fixed

- **Fixed assets leaking between tasks** (#59): `list_assets` hardcoded task id 0 and queried the whole shared asset library, and the model had no way to express a scope filter, so other tasks' assets (especially IPs) became targets and test direction drifted. It now returns only assets within the test scope (`task_scope`) of [this task and directly related tasks], matched by **ownership** rather than literal value: a root domain in scope covers all its subdomains/services/endpoints, a CIDR covers hosts and services in it; fetching an out-of-scope asset by id does not work either. Non-task contexts (Auto/pentest) have no scope and still fall back to the whole library. Also fixes the ownership blind spot where directly IP-addressed hosts (such as `http://1.2.3.4/api`) were not matched by CIDR scope. The UI "Test assets" view (filtered by producing task) is unaffected.
- **Fixed the worker cross-work look-back tools being removed by mistake**: `search_all_worker_traces` / `get_worker_trace` (and `node_detail`) were added to the worker default tool set, then unbound again at startup by an old migration that "narrowed the worker tool surface". They are removed from that unbind list, and databases that ran the old migration get them bound back once.
- **Fixed `/btw` side questions occasionally failing to store**: NUL (`\u0000`) escapes, unsupported by JSONB, are stripped before the side_question checkpoint is written.

### Triggers

#### Fixed

- **Merged trigger sessions deduplicate task descriptions/goals per task**: when several tasks trigger together, the same task's description/goal is no longer repeated in the message, so long goals do not pile up and blow the context.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.9] - 2026-09-11

### Agent

#### Added

- The in-task main Agent supports **multiple sessions**: create, switch and reset context independently; every session is interactive.
- Persistent `/btw` **side questions**: follow-ups without interrupting the main thread, stored and still there after a restart.
- `spawn_task` gains `source_task_ids`: a new task can **inherit the source tasks' assets and findings read-only**.

#### Changed

- Turned off the worker's cross-engagement memory and narrowed its default tools: reading context and cross-work review are planning duties; a worker only executes a single intent and writes back.
- Leaner worker default prompt; `get_worker_output` drops the `terminated` and `worker_name` fields; leaner `insert_assets` / `list_assets` descriptions.

#### Fixed

- Fixed work ending early because of an **empty turn**: a model sometimes spends a whole round on thinking only, with no text and no tool call. The harness sees a natural end (`end_turn` without `tool_use`) and finishes with `completed` + an empty summary, so an unfinished intent stops midway and shows as "the task ended normally with no written summary". None of the five LLM retry layers can reach it: it is not an error, the safe-window retry of the same provider starts from "stream failure", the breaker treats `err == nil` as success, intent reruns only accept `model_error`, and the SDK's empty response retry judges emptiness by "no event was yielded" while thinking deltas are events. The work's Stop hook now recognizes such a turn and injects a continuation instruction so the model carries on with the thinking it already produced. "Resend as is" was deliberately not chosen: these empty turns are usually determined by the shape of prompt and context, a stable behaviour rather than random glitch, so resending only makes the model think again.
- The count reuses **empty response retry count** in "Retry and backoff" on the LLM page (both answer "the model finished but produced nothing substantial", differing only in criterion and method), 2 by default; `-1` turns it off and restores "end on empty turn". It is a **total** limit per intent, not consecutive: the harness already pushes only once for consecutive empty turns, and the quota only refreshes after a real tool turn, so it guards against a "tool → empty → push → tool → empty" loop burning the intent budget. On trigger the log records `[work <worker> · #<intent>] empty turn … injecting continuation instruction (n/N)`. Design: §1.1 of `docs/LLM retry design.md`.
- Fixed `/btw` context budget and input layout in long conversations; in insecure contexts (non-HTTPS access) the side request ID is generated with a fallback.

### Traffic

#### Added

- Findings can **link several pieces of traffic evidence**, with ordering, notes and roles (request/response/corroboration).
- The report Agent **automatically links** relevant traffic evidence before writing the report.
- New Agent **traffic binding switch**, with evidence handoff between Agents completed.

### Tasks

#### Added

- **Session-level finding retests**: a retest runs in its own Agent session, and list and detail show its state.

### Interception

#### Added

- Approval records gain **details and execution audit**: view the tool request context, the model/rule initial judgment, the execution output and argument fingerprint.

### Assets

#### Added

- Task test assets support **DSL search**.

### LLM

#### Fixed

- Fixed the connection test not resending the custom session header, which made opencode zen return 400.

### Network

#### Added

- The HTTP transport of MCP can **skip TLS certificate verification**, to connect to services with self-signed certificates.

### UI

#### Added

- The session list is grouped by Agent, with collapse/expand and independent pinning; conversations can be filtered by Agent.
- The attack path graph renders digest nodes and collapses their members.

#### Fixed

- Fixed a blank screen caused by out-of-sync login credentials.
- Interception messages now clearly say "platform control", so they are not mistaken for a defense on the target side.

### Deployment and updates

#### Added

- **One-click update from the page**: a new "Version and updates" card in system settings, with a hint in the top bar when a new version exists. The flow is download release package → verify `SHA256SUMS` → smoke test → stage → exit and let the supervisor script restart to swap, and the page refreshes itself.
- New supervisor start scripts `start.sh` / `start.bat` as the official entry point (shipped in release packages and Docker images; `install.sh` unchanged), which decide by exit code whether to restart and forward SIGTERM to artex. Verification and swapping are in Go; the scripts stay dumb.
- Automatic fallback: if verification or the smoke test fails the download is discarded and the current version keeps running; after 3 failed starts the new version rolls back to the previous one. The settings page also offers manual rollback (note that the database schema is not reverted).
- Updates only accept GitHub domains over HTTPS and the source is not configurable; development builds disable one-click update. GitHub query results are cached for 30 minutes so the top bar hint does not exhaust the API quota.

#### Known limitations

- Under Docker only the program is replaced, not the image: the toolchain is not upgraded and recreating the container returns to the image version; use `docker compose pull artex` when needed.
- The `skills/` in the release package are not synced, so new built-in skills do not take effect automatically.
- Updating restarts, interrupting running tasks.

### Dependencies

#### Changed

- Upgraded norma to v0.3.7.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)
- [@RuoJi6](https://github.com/RuoJi6)

## [0.3.8] - 2026-09-09

### LLM

#### Added

- New "Retry and backoff" tab on the LLM page: the **count** and **interval** of all five retry layers are configurable. A failed model call passes, from inside out, connect retry (SDK; reset / timeout / 429 / 5xx before streaming), empty response retry (SDK; normal end without content, openai format only), safe-window retry on the same provider (replay after a stream broke before anything was delivered), rotation breaker (cool down and skip after consecutive failures reach the threshold) and intent rerun (rerun the whole intent after a worker ends with model_error); an outer layer only applies when the inner one is exhausted. Each layer has two knobs with the same meaning: empty = the original default count and exponential backoff; a count uses that count; an interval replaces exponential backoff with a fixed one; -1 turns the layer off. The first three follow the endpoint and can override the global default field by field in each model config (pinning only the interval still inherits the global count); breaker and intent rerun are process-wide with a single global value. Changes apply on save without restart. All empty is the current behaviour, byte for byte after upgrading an old database (new columns default to 0, a missing settings key means all defaults). The connection test deliberately ignores these: it has a 30s hard timeout, and stacking user retries would only make a working endpoint fail by timeout. Design: `docs/LLM retry design.md`.
- Each LLM config supports a custom **session header** (`session_header_key`): when set, every LLM request carries this HTTP header with the current session id (chat sessions `conv-<id>`, workers `exp<x>-worker-i<intent>` and so on), for gateways that do prompt caching / sticky routing by a session-id header. The session id is read from the request context, without changing norma, so a shared provider can send different values per session. Old databases are migrated, and the LLM config dialog has a new field.

#### Fixed

- Fixed saving an LLM config failing with `23502` when the session header field was empty: the column is `NOT NULL DEFAULT ''` and `NULLIF($n,'')` had been applied by mistake, writing NULL; the empty string is now passed as is.

### Agent

#### Added

- The wall-clock timeout now **wraps up in place**: relying on norma v0.3.6, `MaxDuration` interrupts the running tool and continues on the live ctx for the wrap-up rounds (writing back what was identified + a summary, terminal state timeout) instead of the worker/planner external hard ctx of `maxDur+90s` killing a stuck run as `aborted_tools`. chat gets the same behaviour through the same harness; mainagent without `MaxDuration` is unaffected.
- Stall fallback: when the planner wakes on heartbeat / no change and the graph has no open or running intent, the opening becomes a stall warning saying no worker is running and no direction is queued, and this round must produce one or more distinct new intents (zero is not allowed).

#### Changed

- Worker prompt restructured: intent / start instructions / raw JSON of anchored assets moved into the system prompt, rebuilt every round, never dropped by compaction, and continuation no longer depends on the first transcript message; the start user message is slimmed to the global overview (degradable, staleness tolerated). The cost is per-intent data in system and no cross-intent cache reuse, a deliberate trade-off for "never losing the intent".
- Leaner planner / worker default text with several practical fixes: the planner distinguishes `recent_done` by state (for blocked/exhausted check the trace before deciding, neither a dead end nor a blind rerun), negative conclusions are "observation / doubtful, not final" and evidence is checked before accepting them, an unmet goal with no open/running intent must produce one (hard floor), depth over coverage; workers write negative conclusions only as "observation + tentative reading", the verdict belongs to the planner, and cross-intent leads go into the fact summary for the planner instead of being chased. reseed appends the new default as a new version and switches to it; user customizations / old versions stay in history for rollback.
- Narrowed the work agent's default tools and asset write-back prompt: a worker only executes and writes back a single intent, while reading context / cross-work review belong to planning, so `list_facts` / `node_detail` / `list_companies` and cross-work search (`search_all_worker_traces` / `list_worker_traces` / `get_worker_trace`) were removed from its defaults, leaving `list_findings` (dedupe before reporting) + `add_finding` / `record_fact` + `insert_assets` / `list_assets`; stale field descriptions conflicting with the `insert_assets` schema (`type=tech`/`on_url`/`props`) were deleted from the prompt. Old databases get a one-time migration removing the bindings; the planner/main bindings of the same name are untouched.

### Exploration graph

#### Added

- **Cold node compaction (cold-digest)**: old, long-inactive intents / facts are folded into digest nodes shown in `graph_overview`; originals are kept permanently and fully restorable by id (lossless storage, only presentation compressed, folding reversible). Coldness is decided by reverse reachability with any live branch meaning hot, with R=6 rounds of debouncing and connected component grouping; background compaction (minor folds uncovered cold blocks, major re-compacts from source and merges fragments) rechecks activity and uses cooldown mutual exclusion, never on the hot path and never overwriting revived nodes. The overview provides `cold_digests` and the per-asset `cold_index`, restored by `expand_digest` / `expand_index`. Overviews of related / inherited tasks reuse their own folded view, and `expand_digest` supports cross-task read-only restore. `expand_digest` / `expand_index` are given to planner and main agent, not workers. All with migrations for old databases.
- `graph_overview` outputs the whole `finding_list`: findings are a task's most valuable product and usually few per task, so the overview carries all of them (unlike facts, which get only a recent window), and planner/worker see every confirmed finding each round without calling `list_findings`. Each entry is reduced to `{id, summary, evidence?, from_intent?, assets?}`, with affected assets given as readable content (url / domain / ip:port) instead of bare ids.

#### Changed

- `graph_overview` no longer lists `hosts`: the coverage block drops the host list (in large tasks up to 500 host strings per round, of limited value to planning), keeping only `host_count`; use `list_assets` for specific hosts. A new top level `done_intents_total` (number of finished intents) sits next to `recent_done_intents`, truncated to ≤15, so the planner knows whether truncation happened when deduplicating.

### Tools

#### Changed

- The default binding of `add_company_scope` moved from worker to planner: defining company asset scope belongs to planning / main control / Auto, workers only explore. New databases seed mainagent/planner/auto, old ones get a one-time migration.
- The planner binds `list_assets` by default: it now has both `list_assets` (DSL search of the whole library) and `list_untested_assets` (untested within scope); old databases are backfilled once without overriding user unbinds.

### Tasks

#### Added

- New "Running Workers" column in the task list: the number of intent nodes of the task with `state='running'`, the same definition as "Running Workers" in the task detail overview; 0 when none.

### Network

#### Added

- New **global egress proxy** setting: all target traffic can leave through one global proxy (http/https/socks5, with `user:pass`). With traffic capture on it is the upstream of the MITM recording proxy (traffic is recorded then sent through the proxy; both the intercept and passthrough paths use the upstream, so the source IP does not leak); with capture off it is injected into the agent's bash environment and WebFetch (`proxyEnv` gains `ALL_PROXY` for socks5). Stored in the settings KV table (no migration), with a new "Global proxy" card in system settings, independent of the web search proxy and the LLM proxy.

### UI

#### Fixed

- Fixed wrong meanings of intent state labels: `exhausted` "exhausted" → "budget exhausted" (it was cut off by the step / time budget and wrote back partial results, the direction was not explored completely), `blocked` "blocked" → "execution error" (model / API / network failures exhausted retries and the intent was basically never tried, it was not blocked by the target / WAF), and added the missing `stopped` "stopped" (work stopped manually by the user).

### Dependencies

#### Changed

- Upgraded norma to v0.3.4: MCP tool output is truncated and spilled to disk (see `651b961`), and later v0.3.6 supports the in-place wall-clock wrap-up.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.7] - 2026-08-31

### LLM

#### Added

- Model configs gain an "output limit", with a choice of request field name: it caps the tokens generated per reply and is sent with every request; 0 (default) = the field is not sent and the server default applies. It differs from the "context window", the model's total capacity, only used locally to compute the compaction threshold and not sent. The field name switch only matters for the `openai` (Chat Completions) format: empty (default) sends `max_tokens`, which most compatible gateways require; OpenAI's official reasoning models (o series / GPT-5) instead only accept `max_completion_tokens` and reject `max_tokens` with `unsupported_parameter`, so such endpoints need the new field selected. The other two formats fix the name (`max_tokens` for Anthropic, `max_output_tokens` for the Responses API), so the switch is greyed out and cleared on save for non-openai formats. It also connects a path that was never wired: planner / worker / chat / main Agent / goal decomposition never set an output limit, openai-style endpoints did not send it and Anthropic used the SDK's 8192 fallback, so adding a setting without wiring it would have had no effect; the value is now resolved per round from the config like "streaming", taking effect the next round after a failover. Behaviour is unchanged after upgrading an old database (new columns default to 0 and an empty field name).
- "Test" in the admin UI now logs the status code and raw gateway response body of every HTTP attempt in the server log (body cut to 4K), to diagnose 401s, quota messages, empty frames, HTML pages and so on, instead of only the collapsed ok / err in the UI. This log does not depend on the "LLM records" switch.

#### Changed

- The task LLM config chain can now be changed in any state, no longer limited to "running / paused / chain exhausted": after a task ends (done / failed / timeout) the main Agent chat still uses the chain, and if a model on it broke you could neither change it nor continue. Both terminal state checks (HTTP and DB transaction) were removed, and the dialog allows editing and saving for finished tasks. Saving a finished task no longer reopens quota-blocked intents (they would move to open with no worker to run them and no longer qualify for "rerun intent"); to continue, rerun the intent or add a goal, which brings the task back to running.

### Agent

#### Changed

- "Send a message to a running Worker to redirect it" now reuses the existing pause / resume + transcript resume mechanism, behaving like the main Agent chat: it used to be its own persisted intervention protocol touching the scheduling barrier, the recovery flow and a dozen activity query filters. The message is now injected as the next round's input and the intent runs directly in a dedicated goroutine, not limited by the 3-slot worker pool; the frontend keeps the message box, restores the "Continue" button, and sending is carried over SSE. No DB schema change. Trade-off: the message lives only in memory without crash recovery, and the task may briefly exceed concurrency by one worker (rare, acceptable).

### Tasks

#### Fixed

- Fixed out-of-memory (OOM) crashes when archiving large tasks: archiving now writes the snapshot as a stream instead of reading the whole task into memory; also closed three recovery gaps on the cold archive path: modern installs keep traffic only in SQLite, so a crash between the PostgreSQL and SQLite commits used to strand an archived task's traffic in hot storage with no recovery; a staging journal is now written whether or not there is a historical directory, and a missing `journal.json` is treated as discardable.
- Fixed the system lagging with many tasks: loading conversations and pages had noticeable delay. The queries for the task list, task context and exploration records were optimized, and the dashboard, chat page and task detail page make fewer duplicate requests.

### Assets

#### Changed

- Removed the "at most 256 rules" limit on company asset scope: companies entering scope IP by IP / domain by domain easily hit it and then had to split into several companies, while the scope is not slower for having more entries. All three limits (backend, frontend, demo mock) were removed; a single rule is still limited to 1024 characters, and the 2 MiB request body limit remains as a backstop (roughly forty to fifty thousand rules).

### Skills

#### Fixed

- Fixed skill archive upload failing with "upload failed: zip: unsupported compression": Go's standard library only has Store / Deflate decompressors, so bzip2 and Zstandard archives written by compression tools in non-default modes could not be read. Both decompressors were added (pure Go, no new external dependencies); for methods that really cannot be read (Deflate64 / LZMA / XZ / PPMd) and encrypted archives, a clear message is now given before extracting, naming the file and method and how to repack, instead of the raw low level error.
- Fixed non-ASCII file names inside skills being rejected as illegal: path validation was an ASCII whitelist `[A-Za-z0-9-_./]`, so a single Chinese-named file in the archive failed the whole upload with "archive contains an illegal path". It is now a Unicode blacklist: file names in any language and spaces are allowed, while control characters, invalid UTF-8, zero-width and bidirectional control characters (RLO file name spoofing), `\ % # ? * : " < > |`, `..`, absolute paths and empty path segments are still rejected, with unchanged path traversal protection. Skill names are relaxed too: ASCII is still limited to lowercase letters, digits and hyphens (the agentskills.io spec), non-ASCII letters such as Chinese can be used directly, but spaces, dots and path separators are not accepted.
- Fixed garbled file names or rejected archives for Chinese zips made by Windows tools: such zips do not set the UTF-8 flag and write names in GBK; names are now decoded with a GBK fallback before path validation. Quoted frontmatter such as `name: "中文技能"` also yields the skill name correctly.

### UI

#### Added

- The findings page gains an "All findings" flat view, now the default, switched by tabs with the existing "Grouped by task" view: the grouped view requires expanding tasks one by one, a detour for scanning across tasks. The flat view is a cross-task table (10/20/50/100 per page) behaving exactly like the grouped view: select and export, expand rows for evidence and detailed report, edit name/class/severity inline, change triage status, dig deeper, delete. Both views share the stat cards and filter bar, switching keeps filters, and the current view and filters are remembered locally; polling only hits the current view and inline edits update both caches, so switching never shows stale data.
- The findings page gains a "By asset" view: an asset tree on the left (company → root domain / IP → subdomain → service → endpoint; the company level only appears when assets belong to one) and on the right the findings of the selected node's whole subtree, sharing the table and filters with the other views. The tree only includes assets with findings, filling ancestor chains as needed (a finding on the deepest endpoint still builds the levels above), and node counts are subtree aggregates deduplicated by finding; findings whose asset was deleted or never linked go to the "Unassigned" bucket. Unlike the other views the asset view does not poll: it queries only on entering, filter changes, edits of findings on the page or the tree's refresh button, since the tree is navigation and need not be recomputed every 5 seconds. Each level shows only the increment over its parent (subdomains drop the root suffix, services show `https :443`, endpoints only the path), with the full value in the tooltip and breadcrumbs; with too many nodes the endpoint/service levels are dropped entirely with a notice, and counts still roll up.

#### Fixed

- Fixed the conversation record being squeezed and unreadable in the session detail on phones: on narrow screens the session list collapses to give the width to the record.

### Dependencies

#### Changed

- Upgraded norma v0.3.2 → v0.3.3: new `Config.MaxTokensField` lets the OpenAI Chat Completions output limit be sent as `max_completion_tokens` instead (reasoning models only accept that key). The two keys are exclusive and only one is sent; the default is still `max_tokens`.
- Upgraded `golang.org/x/mod` v0.37.0 → v0.40.0, fixing two dependency security alerts.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)
- [@neouks](https://github.com/neouks)
- [@begininvoke](https://github.com/begininvoke)

## [0.3.6] - 2026-08-27

### LLM

#### Fixed

- Fixed the "non-streaming" switch reverting to "streaming" when reopened after saving (#69): the DTO of the config list API missed the `streaming` field, so responses never returned it and the frontend fell back to streaming on `undefined`; writing and storage were fine, it just could not be read back. The field was added to the DTO (without `omitempty`, `false` must appear too).
- The connection test now checks that the model really replies and uses the config's real transfer mode (#65): it used to only check HTTP success, so a request that got through with zero reply (thinking burned the budget / text swallowed by a safety policy / a compatibility layer dropping `content`) reported "connected", contradicting the "no answer" seen in sessions; and the test always streamed, so a non-streaming config tested a different path. An empty reply now fails, success shows the model's reply, and the current streaming switch is included, so "test passed" matches "sessions work".

### Agent

#### Changed

- `list_facts` is now paginated with keyword filtering, so many facts no longer blow the context in one call (#74): latest 20 by default, with `limit` (max 100) / `before` cursor / `q` summary keyword, returning `{facts, total, has_more, next_before}`; an over-long summary is truncated by characters (full text via `node_detail`). worker / planner prompts describe the pagination. Old databases get a one-time migration refreshing the new parameter schema into the tool catalog table (`SeedTool` only inserts, otherwise the tool page shows "no parameters").

### Tools

#### Added

- Tool call statistics on the "Tool executions" page (#72): a "Statistics" button opens a dialog with calls, share and failures per tool (by calls, descending); it follows the list's task / keyword filters, covers the whole result set rather than the current page, and loads only when opened.

### Dependencies

#### Changed

- Upgraded norma v0.3.1 → v0.3.2: fixes reasoning/refusal silently dropped in OpenAI-style responses (Responses adds `reasoning_text`), deduplication of the three reasoning field names, bounded retry for empty responses (zero content blocks), and gateway 400s from compaction boundaries cutting tool pairs (also repairing orphans already baked into transcripts).

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)

## [0.3.5] - 2026-08-25

### LLM

#### Added

- Each LLM config can switch streaming / non-streaming (streaming by default): on uses streaming SSE; off uses true non-streaming (`stream:false`, one complete JSON), bypassing poor SSE implementations of some gateways (empty frames, lost thinking frames) at the cost of live progress and live token counts. worker / planner / mainagent / chat / goals resolve it from the active config; the `llmpool` / `llmrec` / task runtime Provider wrappers all support non-streaming; `llm_profiles` gains a `streaming` column, added to old databases with `ALTER` (default `true`, old configs unaffected).
- LLM configs in the OpenAI Responses API format: a third format `openai-responses` (`POST /v1/responses`) alongside Chat Completions / Anthropic; `BaseURL` normalization, default model `gpt-5`; the `format` constraint of `llm_profiles` includes `openai-responses`, with an idempotent migration for old databases; the frontend format dropdown gains "OpenAI (Responses API)". norma upgraded to v0.3.1 (includes the `reasoning_content` echo fix).
- Records raw LLM request/response HTTP: the real wire body is captured at the HTTP transport layer, keeping tool schemas, `tool_use` blocks and raw SSE frames invisible in the normalized view; each of norma's internal retry attempts is kept; `llm_records` gains `raw_request` / `raw_response` columns, added with `ALTER`; the records detail panel gains a "raw" view toggle and copy buttons for request/response (with an `execCommand` fallback for insecure contexts).

### Conversations

#### Changed

- Multi-select in the session list is now a "Multi-select" mode: the default list no longer shows a checkbox per row (cleaner), the header shows "N total + Multi-select"; the button enters selection mode (checkboxes, select all, bulk delete), "Done" leaves and clears, it exits automatically when all deletes succeed (stays on failures to retry); single rename / pin / delete still use the ⋯ menu per row.

### UI

#### Changed

- Better task management, session actions and traffic viewing (#57): task list column sort preference is remembered, inline rename is triggered by an icon (no longer through the menu), and drawer (sheet) interaction and traffic viewing details were improved.

#### Fixed

- Worker asset tags show only domain and IP, with empty tags handled correctly.

### Agent

#### Added

- The planner now verifies quantified acceptance when judging goals: when a goal has a measurable condition (asset test coverage reaching X%, N flags, a certain privilege), `prove_goal` requires checking the measured values in `graph_overview` (`coverage.pct`, findings count and so on); if not met, `prove_goal` is forbidden and intents must close the gap, without marking it met early as "mostly done". Fixes goals requiring 100% coverage being judged done at a measured 40%.

#### Changed

- Rewrote the criteria for "0 intents this round" in the planner prompt: the old text called 0 intents "the most common and important principle", making the planner stop too early while goals were unmet and untested surface remained. 0 intents are now produced only in two cases: ① every direction you can think of is covered by open/running/recent_done intents; ② the next step depends on output of a running work that is not there yet (plan again on the wake-up after it finishes and the graph updates). With a reverse constraint: if there is an uncovered direction not depending on running work, or goals are unmet with untested surface, do not stop because "0 intents is common".
- Strengthened the "evidence bar for negative conclusions" in the worker prompt: for negatives that may make the planner abandon a whole direction, such as "not injectable / port closed / no login entry", exhaust reasonable means within the intent (other encodings/parameters/paths/methods) before concluding; with means unexhausted or weak evidence mark `confidence=inferred`, so a hasty `observed` negative does not weld a whole route shut (early wrong negatives in particular bias direction and are hard to recover from).
- The planner / worker default prompt changes above are appended as a new version and made current by one-time migrations (`reseedPlannerPrompt` / `reseedWorkerPrompt`, each guarded by a settings flag); old versions stay in history and users with customized prompts can restore them.

### Operations

#### Added

- New `reset-password.sh` to reset the admin password (user name fixed to `ARTEX`): works for local / docker deployments, connection info can be given or read from `--dsn`/`$ARTEX_PG_DSN`/`config.json`; a bcrypt hash compatible with backend login is generated in the database with `pgcrypto` and written to `settings.auth.password_hash`, with no restart needed. The password is passed through an environment variable, never in process argv, and escaped against injection.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)
- [@neouks](https://github.com/neouks)

## [0.3.4] - 2026-08-24

### UI

#### Added

- After selecting several tasks in the list their category can be changed in bulk, including "Uncategorized" to remove them from the current category; the batch is written in one transaction, and the only possible failures are tasks deleted after selection.

#### Changed

- "Task category" in the new task form is now a searchable input instead of a dropdown: typing filters existing categories, an unknown name is created and selected with Enter (or "Create" in the dropdown), shown as a removable tag; still limited to one category.

### Conversations

#### Fixed

- Fixed sending being blocked with "LLM not configured, cannot chat" when the session had a selected LLM config but no config was globally active. The pre-send check looked only at the global active config while execution prefers the session's; the resolution is now the same (session/Agent binding first, global fallback).
- The hint when chat is unavailable now depends on the state: with no config at all "add a config", with configs but none active "activate or choose one for this session", instead of always "not configured".

### Agent

#### Added

- For tasks whose goals are all met, intents issued by the main Agent through `add_intent` can be claimed and executed by Workers, then stop: the Planner does not run (no open goal, no planning), so it cannot re-judge the goal met and cancel the new intent; once the frontier drains the task returns to done. Before issuing, the main Agent asks the user, based on the intent's content, whether to register it as a formal goal; if so the task resumes normal autonomous planning.

#### Changed

- `get_worker_trace` / `get_task_worker_trace` no longer error when `step_ids` exceeds the per-call limit (5); they return the first 5 steps in full and report `returned_step_ids` / `omitted_step_ids` / `notice`, saying what was fetched, what was not, and that nothing more is needed if it is enough. Duplicate and invalid ids are removed before counting.

#### Fixed

- The task list is now sorted by task id descending (newest first), replacing sorting by creation time. Tasks created at the same moment had equal timestamps and an unstable order, which with 10 second polling and random in-memory map iteration made them swap places constantly.

### Assets

#### Fixed

- Fixed company ownership recalculation broken by one dirty row: with a host name in `assets.ip` (written by the Agent or asset API), `a.ip::inet` raised `22P02`, so adding/editing company scope and deleting companies all failed and rolled back. A safe conversion `try_inet()` is used instead, skipping illegal values.
- Unparseable `ip` values are no longer skipped silently: after saving company scope you are told how many assets have an invalid `ip` (with ids and values) and that IP/CIDR rules will not attribute them; the same is logged on the server, covering paths without a frontend response (deleting companies, scopesentry sync, Agent writes).
- IP/CIDR matching of task test scope also uses `try_inet()`, replacing a regex guard that only checked the character set (host names made of hex letters such as `abc.def` slipped through and triggered the same error).

#### Changed

- The `ip` field of `ip`, `service` and `endpoint` assets no longer accepts host names: `insert_assets` and the asset API return a per-item error with its `index` and how to fix it (use `type=subdomain` with `domain`, or resolve the A/AAAA record first), so the Agent can correct and reinsert. Other assets in the batch are unaffected and stored normally.

### Contributors

- [@neouks](https://github.com/neouks)

## [0.3.3] - 2026-08-23

### Worker

#### Added

- Running Workers can be paused, resumed and cancelled individually; pause keeps intents, facts and findings, cancel transactionally cleans up the current intent and its direct products after execution exits.
- New `paused` intent state, execution fence and named termination reasons, preventing late blackboard writes after pause, cancel or task deletion.
- Optional task concurrency limit; create, resume, deepen-finding and queue backfill all go through a persisted FIFO admission path.

#### Changed

- The default wall clock of a single Worker run changed from 600 to 1200 seconds; a timed-out task that is revived restarts timing on its next real execution.
- The real execution state of Worker, Planner and main Agent drives the task status badge, fixing "idle" being shown while a Worker runs.
- Worker sessions keep the individual controls and the current session token summary; the model name moved to the right of the current session title.

#### Removed

- Removed Worker multi-select, select all and bulk pause/continue UI, and the Worker bulk control API and mock contract.
- Removed the token badge and tooltip on Worker list rows; the underlying full token ledger and task aggregation API remain.

### LLM

#### Added

- Tasks support an ordered LLM config chain; when a provider's quota exhaustion is clearly identified the next config is used automatically, persisting the current config, exhaustion state and error summary.
- Running and paused tasks support editing the whole chain, reordering and manually switching the current config, effective from the next LLM call.
- Automatic switches, manual switches and full chain exhaustion are written to structured system activities and raise deduplicated notifications through the task activity stream.
- New task role model resolution API, resolving the config and model the next call of Main Agent, Planner and Worker will use.
- Optional global LLM Pool with call order, fallback for a failing specified model, health state, cooldown recovery and manual reset.
- An always-on LLM usage ledger aggregating input, output and cached tokens by task, session, model and config.

#### Changed

- Goal decomposition, Planner, Worker and main Agent share a task-level LLM runtime (resolution priority below).
- Failover reacts only to clear quota, balance or billing errors; ordinary rate limits, auth, network, server and context errors do not switch.
- The LLM config page became a card list with a right drawer editor, offering Pool order, priority, exclusions, health state and recovery actions.
- Chain exhaustion messages wrap on narrow screens; the current model changed from an icon in the session list to a text label with full tooltip next to the session title.
- LLM resolution order for roles in a task is now "Agent binding → task config chain → global": a role with an explicit model always runs on it, unbound roles fall to the task chain, and to the global config when the chain is empty.
- An empty egress proxy means direct connection, without falling back to the `HTTP_PROXY`/`HTTPS_PROXY` environment variables (explicit `ARTEX_LLM_PROXY` is unaffected); the proxy field accepts `socks5://user:pass@host:port` with credentials.

#### Fixed

- Transient streaming failures before commit (no output yet) are retried with safe backoff on the same provider, greatly reducing "stopped after one or two tools, no summary, terminal `model_error`"; quota exhaustion, context too long and deterministic 4xx errors are not retried and still go to failover and compaction recovery.

#### Removed

- Removed the icon-style LLM marker in the session list, to avoid confusion with the Worker state icon.

### UI

#### Added

- Tasks support creating, renaming, deleting and filtering global categories; a category can be chosen when creating a task.
- Global task template CRUD and a right management drawer; new tasks can load a preset description and goal, or save the current content as a template.
- New tasks can link several source tasks and several company asset scopes; company scope is entered in one multiline box that recognizes domains, URLs, IPs, CIDRs, ICPs and company keywords.
- Task test assets can be added and removed live, recording sources such as manual, company, inheritance or Agent discovery; the Worker session title shows the current test asset and source summary.
- The findings page groups by task with independent paging per group, and a finding can be given a description to create a high priority deepening intent.
- Conversations support rename, pin, unpin and delete; the task list supports bulk pause and continue on the current page.
- Traffic and tool execution details moved to a right drawer; HTTP messages include `Host` and highlight the request line, status code, headers, JSON and markup bodies.
- The task list action column gains "Details" and "Pause/Continue" buttons; the send key of conversations is configurable in system settings (`Enter` / `Cmd+Enter` and so on), and the web search section gains a proxy field.
- The badge right of the session title shows the LLM config name, with the model ID moved to a hover tooltip; tasks can have an optional name, and the task list gains a name column and search (falling back to the description when empty).
- The skills page shows use count, last used time and missing dependencies, to find skills that are not working or not installed.

#### Changed

- Task titles are focusable detail links; task assets, company assets, finding task groups and findings within groups use real server pagination, stable sorting and exact totals.
- Adding a company uses a right drawer, and scope entry is one multiline text with live recognition, validation and type preview.
- The main Agent input grows automatically, `Enter` sends, `Shift+Enter` breaks the line, and IME composition no longer sends by mistake.
- Agent previews, task reports and related details use shared Markdown rendering; delete confirmation, long errors and mobile drawer width fixed.
- The task template selector shows and searches by template name and submits the template ID; the system's original font size is restored and the app version shows `0.3.3`.
- Task total and current session tokens highlight only the input, cache read and output numbers; the send button uses a simpler up arrow icon.
- The test scope in the task overview shows company names instead of IDs.

#### Fixed

- Ordinary text containing dots is no longer mistaken for an ICP number.
- Fixed names in the variable catalog colliding with global runtime variables (such as `{{.Now}}`), which rendered duplicate keys in the Agent editor's variable list.

#### Removed

- Removed the separate "enter" button on task cards; click the task title to open details.
- Removed the dashboard "New task" button, the Logo URL field when adding a company, and the finding count badges at the top of the findings page and in task groups.
- Reverted the 10% global font enlargement and removed the Worker checkboxes, model icons and per-row token counts from the session list.

### Agent

#### Added

- New tasks can link several existing tasks and inherit, live and read-only, the direct source tasks' goals, facts, findings, completed intents, asset scope and blackboard context.
- Blackboard read tools can query source task nodes, facts, findings and execution traces on demand; inherited nodes are marked with their source and every write tool refuses to modify them.
- Company scope tools support domains, URLs, IPs, CIDRs, ICPs and company keywords; keywords only hint the Agent's scope and do not take part in automatic asset ownership.
- Deepening a finding creates, in the original task, a high priority manual Worker intent with asset anchors and a `derived_from` edge.
- A "Goal management" card in the overview to view, add, edit and delete goals by hand; adding or editing notifies the Planner and revives the task, deleting hard-deletes the goal node (cascading edges and anchors) without reviving.
- The main Agent has the `steer_work` tool by default to inject corrections into a running Worker in real time without interrupting or losing progress (it still checks the intent belongs to this task).

#### Changed

- Source task intents do not enter the new task's frontier; the new task keeps its own exploration, execution queue, working directory and conversation history.
- Deleting a running intent no longer destroys data: it stops at `stopped`, requires a deletion reason, attaches the reason to the intent as a fact and writes it into the payload, and the planner is triggered by `cancelled` (intent content and reason are kept).
- The main Agent chat is driven by the server activity stream and restores input when sending fails; opening a session scrolls to the bottom and keeps the last reply visible after lazy loading of details.
- Pausing a task stops the current main Agent, Planner and Worker calls but does not block the user from starting a new main Agent orchestration session while paused.
- Cancel, shutdown and stream interruption keep the real termination reason, generated content, turns, duration, tokens and unreturned tool calls.

#### Removed

- Removed the main Agent client's optimistic message echo, avoiding duplicate messages and cross-session streams on pause, failure or concurrent activity.

### Constraints

#### Added

- Goal decomposition first extracts operating constraints (allow/deny) before splitting goals, and the main Agent can add more at runtime; constraints are injected with top priority into the Planner and Worker system prompts, and the debiased diversity and surface expansion exploration explicitly obeys them.
- A "Constraint management" card in the overview with create/edit/delete APIs; injection can be switched separately for Planner and Worker (both on by default, read each round, effective immediately). The new table `task_constraints` uses `CREATE TABLE IF NOT EXISTS`, created automatically on old databases.

### Interception

#### Added

- Command interception adds model fallback approval beyond regex/string rules: when no rule matches, a model judges `ALLOW`/`ASK`/`DENY`, with configurable fallback on failure and approval timeout action; the interception page has two tabs, "Rules / Model config", and model verdicts are labelled with a `[Model]` prefix and reason.

#### Fixed

- Hardened judge output parsing so a correct `DENY` is not mistaken for allow.

### Traffic

#### Changed

- Traffic recording stores whole exchanges in SQLite (large bodies spill into hash-deduplicated blob buckets), with a trigram full-text index on text bodies supporting arbitrary substrings and Chinese search; deletion became a single SQL transaction, from hours to milliseconds, without stopping recording. Adds streaming download of large bodies and a full-text parameter for `traffic_search`; old file tree data needs no migration and remains readable, searchable and deletable.

### Tasks and assets

#### Added

- New "asset coverage feature" switch at task creation (on by default): off means coverage is neither computed nor shown, the graph shows assets only, `task_scope` is not accumulated automatically and related tools are removed from Planner / main Agent; company linking is unaffected.
- `insert_assets` gains a per-asset `related` flag (default `true`): effective only with coverage on, `false` only enters the shared asset library without counting toward this task's coverage (such as sites or unrelated assets found along the way).
- Company scope and task test assets recognize domains, URLs, IPs, CIDRs, ICPs and keyword text; domains/IPs create or reuse global assets, CIDRs/ICPs/keywords are kept as task scope context.

### Build

- `build.sh --release` builds Linux amd64/arm64, macOS amd64/arm64 and Windows amd64 at once and produces zip release packages with `skills/`, the config example and README.
- Uses the Go linker to strip debug info and produces zip packages; UPX is now explicitly optional, to avoid its self-extracting ELF segfaulting at startup on some Linux systems.
- The Release Workflow smoke-tests the Linux amd64 binary and ships `SHA256SUMS` with the packages.

### Contributors

- [@neouks](https://github.com/neouks)

## [0.3.2] - 2026-08-20

### Added

- New tasks can link several existing tasks and inherit, live and read-only, the direct source tasks' facts, findings, completed intents, asset scope and blackboard context; the new task keeps its own execution queue, working directory and session history.
- Tasks support an ordered LLM config chain. When provider quota exhaustion is clearly identified the next config is used automatically, persisting the current config, exhaustion state and structured audit activities.
- Running and paused tasks support editing the LLM config chain, reordering and manually switching the current config; automatic switches, manual switches and chain exhaustion are notified on the task detail page.
- Running Workers support pause, resume and cancel. Pause keeps blackboard data; cancel transactionally cleans up the intent and its directly produced facts, findings and execution records after the Worker stops writing.
- Deleting a task can optionally also clean associated assets, traffic, findings and files on disk, with a deletion barrier, concurrency protection and auditable deletion statistics.
- Optional task concurrency limit; new tasks beyond it queue FIFO and start automatically when a slot frees up.
- Added task asset pagination, company asset pagination, task category statistics and a paginated intent mock contract.
- Added the `build.sh` single-binary build script, with static frontend export, resource embedding, cross-platform targets and build version injection.

### Changed

- The explicit task-level LLM config chain coexists with the global LLM Pool; an explicit chain keeps strict quota failover semantics, and without one Agent bindings and global config rules apply.
- The main Agent input supports auto-growing multiline input, `Enter` sends, `Shift+Enter` breaks the line, and IME composition no longer sends by mistake.
- Planner, Worker and main Agent share a task-level LLM runtime; a task chain uses the smallest context window among candidates as the safe compaction threshold.
- The task detail page shows running, idle and paused states from real LLM call state; source task facts, findings, intents, asset references and graph nodes are marked with their source and stay read-only.
- Agent previews, task reports and related detail views use a shared Markdown rendering component.
- LLM model configs use cards and drawers, with independent scrolling of the model list in the drawer.
- Task pause no longer blocks main Agent chat: the main Agent orchestration session is independent of task pause and new messages can be sent while paused (pause only stops the round in progress).
- The default wall clock of a single Worker run changed from 600 to 1200 seconds.

### Fixed

- Removed the optimistic echo of the main Agent console in favour of pure server data rendering, fixing scrambled messages and content of other sessions leaking in after pause or send failure.
- Opening a main Agent session scrolls to the bottom and shows the last reply in full: after its full content lazy-loads and expands, it sticks to the bottom instead of being pushed off screen.
- Fixed the main Agent session still running after a task was paused, and the main Agent not being stopped when the orchestration Agent paused a task.
- Fixed the task status badge and action buttons being out of sync when the task had completed or Planner, Worker or main Agent were actually running.
- Fixed possible late blackboard writes or leftover files between Worker cancel, task deletion and concurrent writes.
- Fixed broken Markdown preview, long delete confirmation text overflowing, mobile width and misaligned buttons on the task detail page.
- Added named termination reasons to every Agent cancel path; activity details show who cancelled, terminal state, turns, duration, token usage and unreturned tool calls.
- Fixed a race on backend shutdown where the parent context could overwrite the named `shutdown` reason, and garbled Chinese activity summaries caused by truncating by bytes.
- Fixed cancel events with partial streaming output losing the real termination reason, while keeping the content generated before cancel.

### Contributors

- [@Autumn-27](https://github.com/Autumn-27)
- [@neouks](https://github.com/neouks)

[Unreleased]: https://github.com/Autumn-27/ARTEX/compare/v0.3.10...HEAD
[0.3.10]: https://github.com/Autumn-27/ARTEX/compare/v0.3.9...v0.3.10
[0.3.9]: https://github.com/Autumn-27/ARTEX/compare/v0.3.8...v0.3.9
[0.3.8]: https://github.com/Autumn-27/ARTEX/compare/v0.3.7...v0.3.8
[0.3.7]: https://github.com/Autumn-27/ARTEX/compare/v0.3.6...v0.3.7
[0.3.6]: https://github.com/Autumn-27/ARTEX/compare/v0.3.5...v0.3.6
[0.3.5]: https://github.com/Autumn-27/ARTEX/compare/v0.3.4...v0.3.5
[0.3.4]: https://github.com/Autumn-27/ARTEX/compare/v0.3.3...v0.3.4
[0.3.3]: https://github.com/Autumn-27/ARTEX/compare/v0.3.2...v0.3.3
[0.3.2]: https://github.com/Autumn-27/ARTEX/compare/v0.3.1...v0.3.2
