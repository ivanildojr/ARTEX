# ARTEX `/btw`

Normal chat, the task MainAgent and the current task's own Workers support independent side questions. Type `/btw question` in the main input to submit; an empty `/btw` or the "Side question" button opens the history. Desktop uses a resizable sidebar, mobile a Drawer.

Side answers are generated from a snapshot of the Agent context at submit time, with streaming display, follow-ups, stop and clear. Closing the panel, refreshing the page or dropping SSE does not cancel the model request. Stop only affects the current side question; clear cancels it and deletes the side history while keeping the main context snapshot.

## Implementation boundaries

Uses Go, norma v0.3.7, Next.js and the existing Markdown / ResizablePanel / Drawer / AlertDialog components; norma's source was not modified and no dependency was added for side questions. Planner, Workers inherited from other tasks and tool-type subtask escalation are out of scope.

```mermaid
flowchart LR
    A[Main Agent QueryDeps] --> B[Actual Provider binding]
    B --> C[Immutable structured snapshot]
    B --> D[Main Agent normal tool loop]
    C --> E[(PostgreSQL latest snapshot)]
    E --> F[Snapshot + recent successful side Q&A + question]
    F --> G[SideQuestionService single Provider request]
    G --> H[(Separate side history and usage)]
    H --> I[Accumulated answer SSE / side panel]
```

- `capture.go` only marks main loop requests at `Options.Deps.CallModel / CallModelSync`. The Provider decorator sits inside the concrete model, after the outer routing pool selection, so it records the model actually chosen; compaction and summary requests do not overwrite the snapshot.
- Snapshots are published at request start, complete model reply and run terminal state. Half-generated replies are not published; tool calls stay paired through norma's `MessagesForAPI`, and tool results enter the snapshot at the next main model request or run end. A stream abort keeps the previous valid boundary.
- Snapshots deep-copy structured messages, system prompt, tool definitions and generation parameters through JSON. Model inference holds no snapshot lock or database transaction.
- `SideQuestionService` calls the concrete Provider; if needed it first generates a side summary, and the final answer may be reduced and retried once only on a first context overflow with no text/tool call output yet. It creates no agent session, is not wired to the tool executor, main transcript, activity stream or task graph, and does not go through the task model failover chain. Answers keep tool definitions for compatibility with existing structured tool context; summary requests provide no tools. Newly returned tool calls have no execution path.
- One running request per parent session, at most four per service process, 120 second timeout each. Side questions use an independent cancel context under the service lifecycle.
- Side requests keep the model config reference and a non-sensitive identity summary; credentials are taken from the existing config at request time. If the config is deleted or identity fields such as model, protocol or address change, the main Agent must run first to update the snapshot. Tests do not change the product's default model.

## Persistence and recovery

`db/schema.sql` creates `side_question_sessions` and `side_question_requests` automatically. The former keeps the parent resource, latest snapshot, run number, version and clear version; the latter the question, accumulated answer, state, model, snapshot time, usage, event sequence and pagination sequence.

The parent session key is the conversation ID, or task ID + exploration ID + intent ID. Workers are not named by reusable execution slots.

Snapshots are merged per parent session and flushed every 250 ms; the database compares `(run_id, version)` so old versions cannot overwrite. The selected snapshot is saved again before a side question is submitted. Large snapshots are released from memory after a successful save; on failure the pending version is kept. Accumulated answer text is written at most every 250 ms as stream events arrive, and the terminal state is saved immediately with limited retry on database errors.

At startup, leftover `running` requests are marked `interrupted`, keeping the stored partial answer and usage without replaying the request. The last saved context can be used directly for the next question. Old sessions without a snapshot require running the main Agent first; context is not rebuilt from UI activity records.

Clear increments the clear version and deletes requests; conditional updates stop late callbacks from writing back. Physical deletion of parent resources relies on foreign key cascades; logical Worker deletion deletes side data in the same transaction and rejects later late snapshots. Task archiving first blocks new requests, waits for the main flow to stop, cancels and waits for side data to be stored; the archive format is v3 and stays compatible with v1/v2 without side tables.

The full history is kept, returning at most 20 entries per page by ordinal cursor. Model requests replay at most the last 20 successful Q&A verbatim, also limited by a token budget; older ones are kept in a separate rolling summary. When the main context exceeds the budget only the old part of the side copy is summarized, keeping recent structured tool calls and results. Summary, preparation progress and usage are subject to the side question's concurrency, cancel and 120 second limits. See [context budget and open source references](CONTEXT_BUDGET.md).

## HTTP contract

The following paths serve as `{parent}`, with the existing authentication and resource checks:

- `/api/conversations/{id}`
- `/api/tasks/{id}/chat`
- `/api/tasks/{id}/intents/{iid}`

| Request | Response and behaviour |
| --- | --- |
| `GET {parent}/side-questions?before={ordinal}` | `items` newest first, a separate `current` running state, `snapshot` metadata, `next_cursor`; cursor 0 means latest page / no next page |
| `POST {parent}/side-questions` | JSON `{ "question": "…", "client_request_id": "UUID" }`; a new request returns 202 and the request object; the same ID and question returns the existing object with 200 |
| `DELETE {parent}/side-questions` | Cancels and clears the side Q&A of the current parent session |
| `GET /api/side-questions/{requestID}/events` | `snapshot` SSE events, `id` an increasing sequence, `data` the full accumulated request object; `cleared` is sent on clear |
| `POST /api/side-questions/{requestID}/cancel` | Explicit cancel; the terminal state can be read from history or SSE |

Questions are limited to 4000 characters. No snapshot, changed model config, busy parent session or idempotency ID conflict return 409; the global concurrency limit returns 429. Every SSE connection first sends the accumulated state, not relying on text the client received before. The frontend merges by request ID + sequence and drops old callbacks on parent session switch or clear.

## Verification and references

Automated checks, real model use and known limitations are in [VALIDATION.md](VALIDATION.md).

The independent request draws on [Grok CLI side-question.ts (pinned commit)](https://github.com/superagent-ai/grok-cli/blob/fb97af83f06dca873281d60168430f06c8de6324/src/utils/side-question.ts), run isolation on [OpenCode (pinned commit)](https://github.com/anomalyco/opencode/tree/b3f1a96c6dd7adeb28b36dd11add1998fc84d67b). ARTEX's context uses norma's structured messages, not text stitched from frontend logs.
