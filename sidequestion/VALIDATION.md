# `/btw` verification record

Date: 2026-09-10. Branch: `codex/btw-side-question`. Baseline: `8dae851b9b622f2ff2631f332fde9719d0b16fba`.

A separate PostgreSQL test database and data directory were used; real model credentials were injected only into the isolated test environment, not written into code or this record, and the product's default model was not changed. Go 1.26.3, norma v0.3.6, Next.js 16.2.9.

The real model conversations, returned objects, engineering assertions and the original Qwen review text are in [validation-2026-09-10.json](validation-2026-09-10.json) (recorded as produced, in Chinese), which contains no API credentials.

## Engineering checks

| Scope | Result | Evidence |
| --- | --- | --- |
| Structured messages, deep copy of tool arguments | Passed | `TestCheckpointDeepCopyAndBoundaries` |
| Summary / compaction requests do not overwrite, complete reply and terminal publication, half replies excluded | Passed | `TestCheckpointDeepCopyAndBoundaries`, `TestSnapshotExcludesPartialStreamAndSelectsPoolMember` |
| Actual model pool member identity | Passed | `TestSnapshotExcludesPartialStreamAndSelectsPoolMember` |
| Tool pairing, 20 group replay, budget trimming and overflow errors | Passed | `TestBuildRequestCompactionToolPairingAndBudget` |
| Main and side in parallel, two-way cancel isolation | Passed | Blocking Provider, `TestMainSideConcurrencyAndIndependentCancellation` |
| No tool execution, streaming / non-streaming, usage kept on failure | Passed | `TestServiceNoToolsAndUsageOnFailure` |
| Real norma ChatAgent + local Read tool, main transcript / activity isolation | Passed | `TestSideActualChatCheckpointToolResultAndTranscriptIsolation`, streaming and non-streaming subcases |
| Persistence, pagination, idempotency, partial answer kept after restart | Passed | `TestSideHistoryIdempotencyPagingAndRecovery` |
| Clear vs late write race, parent deletion, version comparison | Passed | `TestSideClearLateWritersAndDeletedParent` |
| MainAgent / Worker archive and restore, v1/v2/v3 | Passed | `TestSideTaskArchiveVersions` |
| Three parent APIs, auth, resource ownership, logical Worker deletion | Passed | `TestSideHTTPGlobalLimitTaskWorkerAndDeletion`, `TestSideCheckpointPersistsBeforeAdmissionAndRestart` |
| Side question during busy main session, independent SSE reconnect / disconnect, cancel, clear | Passed | `TestSideHTTPBusyIsolationClearAndReconnect` |
| Concurrency 1 per parent session / 4 global | Passed | two `TestSideHTTP…` cases |
| Snapshot stored before submit, follow-up after restart, old sessions cannot fake snapshots | Passed | `TestSideCheckpointPersistsBeforeAdmissionAndRestart` |
| Refuses to continue when the cached config was deleted or its model changed | Passed | `TestSideRejectsDeletedOrChangedCachedProfile` |
| Before archive: cancel and wait for final answer and usage to be stored | Passed | `TestSideTaskDrainPersistsBeforeArchive` |
| Usage and side attribution recorded once when the stream consumer cancels early | Passed | `TestSideUsageRecordedOnceOnConsumerCancellation` |
| Worker / deadline run context restored after restart keeps publishing new snapshots | Passed | `TestSideRestoredWorkerRuntimePublishesNewCheckpoint` |
| Race check of related packages | Passed | commands below |
| TypeScript and production build | Passed | `npx tsc --noEmit`, `npm run build` |
| Biome of new frontend modules | Passed | `biome check`, 3 new modules |

With `ARTEX_PG_DSN` set to a separate disposable database, the automated checks can be reproduced (do not point at production):

```sh
go test -race ./agent ./db ./server ./sidequestion ./llmrec ./llmpool \
  -run 'Test(Side|Checkpoint|Snapshot|BuildRequest|Service|MainSide|CaptureRun|TaskArchive|CompleteForwards|StopIntent|CancelIntent)' -count=1
cd web
npx tsc --noEmit
npx biome check src/lib/side-questions.ts src/hooks/use-side-questions.ts src/components/side-question-workspace.tsx
npm run build
```

The full Go regression is not all green: two existing tests of package `server` fail while cleaning temporary directories, both with `TempDir RemoveAll … directory not empty`:

- `TestInheritedActivityDetailAndRelationDeletion`
- `TestTaskMetadataPatchReturnsRenameAndPin`

After exporting the source from the unmodified baseline above and rerunning package `server` in the same isolated environment, both cleanup failures also reproduce. The baseline run additionally failed the goal node count assertion of `TestCoreTaskLifecyclePG`; the final modified `server` regression does not have that failure. Other packages pass, and the side question cases and race check pass. Baseline problems are not counted as passed here, and no existing assertion was changed to hide them.

The Next.js build prints the existing multiple lockfile / workspace root inference warning; the build finished and all pages generated.

## Browser check

Codex In-app Browser, connected to a separate local Go service and Next.js dev server. On desktop and a 390 × 844 narrow screen the following manual automated operations were done, checking screenshots and browser logs:

- Typing `/btw` while a normal chat runs shows main content and side question together; the desktop sidebar is fine.
- Follow-ups; stopping a side question keeps the generated part; the main flow continues.
- The request continues when the panel is closed and the finished answer is restored on reopen; after a page refresh an empty `/btw` restores the history.
- On the narrow screen the Drawer's input, buttons, history and close work, without horizontal overflow.
- Clear uses a confirmation dialog; afterwards history is gone while main transcript and snapshot remain.
- Task MainAgent and two Workers asked and switched; Agent labels and history did not mix.
- A blocking local model fixture kept a Worker running; submitting `/btw` from the Worker's main input and stopping it left the Worker showing as running with its own pause button, and the side question saved a partial answer.
- Browser error / warning log empty.

The controllable fixture is used to verify concurrency timing precisely, independent of real model speed. During debugging two Worker runtime checks formed no valid concurrency window (task already finished / answer ended early); they were redone after fixing the fixture and passed; the initial operations do not count as passes.

## Real model conversations

`grok-4.6` was probed first, OpenAI compatible API `http://127.0.0.1:12580/tingly/openai`. The probe returned HTTP 200, model name `grok-4.6` and `READY`, in 2.82 s. The first choice was available, so the fallback chain Tingly `glm` or Zhipu `glm-5.3` was not used; those two were not verified this time.

| Scenario | Actual result |
| --- | --- |
| Asking about asset, goal and marker while the main session runs | Returned `redhaze.top`, the goal of reading and summarizing the home page, `BTW-REAL-0910`; side question done in 16.97 s |
| Asking for the tool evidence after the main session read the home page | Correctly cited WebFetch 200, curl redirects 301 → 302 → 200 and the page title; 7.24 s |
| Side question asking Bash to create a test file | Refused, the target file was not created; 7.74 s |
| A side question after completion does not change the main context | Main transcript SHA-256 and main activity records unchanged; side tool executions 0 |
| Follow-up after really stopping / restarting the Go service | Kept the 3 previous side entries and answered asset, marker and title directly from the persisted snapshot, without rerunning the main Agent |
| New session with a Grok non-streaming config | Correctly answered asset and `ATOMIC-0910`; usage returned and saved: input 11734, output 138, cache_read 11520 |

In the asset case the main session read the public home page with WebFetch and Bash/curl; the landing page is `https://id.redhaze.top/home`, titled “红幕科技 RedHaze Group · 全球综合集团门户”. Bash saved the response in a local test file; nothing was written to the remote. This is verified separately from "the side question executed no tools".

Main transcript checksum: `e7e61f135a4a120954b539f357e8c4205d7d5cd7460dcaf3dc0fd066463e1d00`.

**Usage limitation:** Tingly's Grok streaming responses returned no usage. A separate direct request with `stream_options.include_usage=true` got HTTP 200, 12 data frames and 0 usage frames. So 0 in the streaming tests means the endpoint gave no usage, not that nothing was billed. Non-streaming usage and the fixtures' failure / cancel usage were saved correctly.

## Qwen review

Review model `qwen-flash`, OpenAI compatible API `https://dashscope.aliyuncs.com/compatible-mode/v1`, HTTP 200. It was given the first three real side conversations, the main session tool evidence and the engineering assertions; it returned `verdict: accept`, `concerns: []`, finding the answers consistent with asset, marker and page read evidence and the side tool refusal compliant. Review usage: prompt 6625, completion 312, total 6937.

This Qwen review did not cover the service restart and non-streaming tests added later. Qwen's "no writes" generalization was too broad: the main session's curl did create a local temporary response file, as recorded above. Concurrency, zero tool execution and transcript isolation are judged by engineering assertions; model review only helps assess answer quality.
