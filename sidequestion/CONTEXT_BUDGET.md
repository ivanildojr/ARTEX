# Side question long conversations and context budget

Fixed 2026-09-11. The former implementation treated the character count of the request JSON as tokens and inherited the main task's 32K output reservation, so with much HTML, JS and tool output, normal side questions were rejected early.

## Open source implementations checked

- [Grok CLI side context](https://github.com/superagent-ai/grok-cli/blob/fb97af83f06dca873281d60168430f06c8de6324/src/agent/agent.ts#L739): excerpts from recent user and assistant text, a character budget of about 2000, at most 400 characters each. No continuous side Q&A history on this path.
- [Grok CLI independent request](https://github.com/superagent-ai/grok-cli/blob/fb97af83f06dca873281d60168430f06c8de6324/src/utils/side-question.ts): independent abort signal; output limit 2048 tokens when the model supports it; no tools.
- [Grok CLI main session compaction](https://github.com/superagent-ai/grok-cli/blob/fb97af83f06dca873281d60168430f06c8de6324/src/agent/compaction.ts): estimates tokens, keeps recent content, updates new content into the old summary and handles cross-turn truncation.
- [OpenCode session compaction](https://github.com/anomalyco/opencode/blob/b3f1a96c6dd7adeb28b36dd11add1998fc84d67b/packages/core/src/session/compaction.ts): full request estimate, output/buffer reservation, recent content plus rolling summary, tool-free summary requests; its default recent budget is 8000 and summary output limit 4096 tokens.
- [OpenCode overflow recovery](https://github.com/anomalyco/opencode/blob/b3f1a96c6dd7adeb28b36dd11add1998fc84d67b/packages/core/src/session/runner/llm.ts): overflow recovery is attempted only before assistant output starts, and the recovered call does not enter the same recovery path again.

ARTEX borrows the separate output budget, recent content plus rolling summary and bounded recovery. It keeps norma v0.3.6 structured messages and tool pairing, without copying Grok's text excerpts, and does not write OpenCode-style main session compaction events into ARTEX's main transcript.

## Request budget and execution

- Messages use norma's per content block UTF-8 byte estimate with a 4/3 margin, plus system prompt, tool schemas and message envelope overhead. The estimate is not an exact model token count.
- Side output is at most 8192 tokens by default and never above the main config's output limit. The service environment variable `ARTEX_BTW_MAX_OUTPUT_TOKENS` sets a limit of 256–32768; it does not change the product's default model or main task parameters.
- The input budget is the context window minus the output limit and a safety margin; an unknown window uses the platform default 200K. The margin is 5% of the window, at least 128 and at most 8192 tokens.
- Successful Q&A are loaded in batches of at most 20 by increasing ordinal. At most 20 are kept verbatim, with a token budget of at most 1/4 of the input budget and no more than 16K.
- Excess Q&A are folded into a rolling summary. The summary carries its history source and context time; old assistant answers are not new tool evidence, and on conflict the latest main snapshot prevails.
- If the main context is still too long, only old messages in a copy are summarized, keeping at most 8K recent tokens; the cut never splits a tool call from its result. An oversized single group is summarized whole.
- Summary input is chunked UTF-8 safely by the actual remaining window, output limit 2048 tokens; empty, truncated, tool-calling or over-budget summaries are not cached. At most 12 summary calls per side question under the same 120 second timeout; reaching the limit fails explicitly without looping forever.
- If the model returns context overflow the first time with no text or tool call output yet, reduce further and retry at most once; if the estimate did not decrease, stop recovering immediately. Other model errors and partial streaming output do not trigger it.
- All usage obtained, including summaries, failed attempts and cancellation, is added to the same side request. When the Provider returns no usage it can only be recorded as zero; estimates are never passed off as actual usage.

## Persistence and UI

`side_question_sessions.memory` keeps the summary of old Q&A, the covered ordinal and the main context summary cached by snapshot identity. `side_question_requests.context_info` keeps the preparation stage, number of groups replayed, summary use and budget estimate.

Summaries are saved only while the original request is running and the clear version matches; clear also removes the cache, and late writes do not restore cleared data. A new snapshot does not reuse an old snapshot's summary. Summary fields are saved with v3 task archives; restoring an old v3 without them fills empty objects, and v1/v2 stay compatible.

POST accepts and returns the request first; preparation and compaction run in the background without holding the admission lock or a database transaction. SSE/history show the preparing, organizing Q&A, compacting copy and answering stages; a compaction failure is saved as the failed terminal state of that side request. The frontend keeps the error and restores the draft of the failed question, without a floating notification covering the input; history polling no longer clears submit errors.

## Verification record

- Replay of 19/20/21/50 groups, retention of old conclusions across 20 groups, summary cache reuse after restart: automated, passed.
- Very long Chinese answers and code context, chunked request budget, tool pairing, snapshot immutability, cache invalidation on new snapshot: automated, passed.
- Summary failure/cancel/truncation/over length/tool return, clear race, call limit, single overflow recovery and no retry on partial stream: automated, passed.
- Pagination, restart, v1/v2/v3 archives, archive restore of summary cache and budget metadata, old v3 missing new fields, 20 parent sessions sharing four concurrency slots on a separate PostgreSQL: passed.
- Go candidate service build, frontend TypeScript check, Biome check of modified components and a Next.js production build in a separate directory: passed.
- Built-in browser with a separate UI fixture at 1280×720 and 390×844 verified the organizing stage, summary scope hint, draft restore after failure, no floating error notification, no horizontal overflow and no console errors. The temporary fixture was removed.
- Read-only replay of existing local Worker snapshots passed the new budget check; for example Worker #3's 293085 character snapshot is no longer rejected by the local character count. No external model call was made here.
- A real conversation test sending a private Worker snapshot to Grok was refused by the automatic approval review, was not run and does not count as passed.
- 2026-09-11 00:37 the local backend was restarted at the user's request, keeping the database, data directory and login config. The running file matched the candidate binary's SHA-256; `/api/health` through backend and frontend proxy returned OK.

Verification commands (use only a separate test database):

```sh
go test -race ./sidequestion ./db ./server -run 'TestSide|TestCheckpoint|TestSnapshot|TestBuildRequest|TestService|TestMainSide|TestTaskArchive' -count=1
go build ./cmd/artex
npx tsc --noEmit
npm run build -- --webpack
```

The frontend production build uses a separate copy so the current preview's `.next` is not overwritten. The candidate service is at `/private/tmp/artex-btw-budget-candidate`, copied to `/private/tmp/artex-btw-preview/artex` and started; the original binary is backed up as `artex.before-context-budget` in the same directory.
