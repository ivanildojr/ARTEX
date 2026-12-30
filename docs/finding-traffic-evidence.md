# Multiple traffic evidence per finding

"Related traffic" in the finding detail supports cross-page multi-select, a role and note, ordering and unlinking. Records can also be multi-selected on the traffic page and linked to one existing finding at once. Finding evidence inherited by a task is read-only; change it in the source task.

"Agent automatic traffic binding" in system settings is off by default; it is read and changed through `agent_traffic_binding` of `/api/settings`. Turning it on adds token cost from reading requests/responses, tool calls and prompts; the next Agent round uses the new setting. When off, the automatic binding parameters and the binding tool are hidden, the guidance is not injected, and new automatic bindings submitted by already running sessions are rejected. Manual binding, traffic capture, and reading and exporting saved evidence are unaffected.

When on, the default flow is "finding stored → report Agent triggered automatically → verify and bind traffic → write the report for the latest evidence version". The reporter keeps the verification command, key output, existing real traffic IDs and their roles in `evidence`; the report Agent combines the finding detail and execution records, verifies with `traffic_search` / `traffic_get`, calls `bind_finding_traffic`, then reads the latest `version` and saves the report. When off, the report Agent gets no extra raw traffic search/read tools and binds nothing automatically; it can still read manually bound snapshots and generate reports.

Existing callers stay compatible: `traffic_refs` / `evidence_hint_id` of `report_finding` can still bind immediately and explicitly. Binding is optional: for non-HTTP findings such as TCP, uncaptured traffic or when the exact record cannot be found, omit the references and reporting and report writing work normally; keep other verifiable evidence such as command output and logs, preferably explaining why nothing was bound, with no new required field. Submitted IDs must all be valid with complete bodies. Any failure rolls back that binding operation; when explicit binding with a report fails, the whole report rolls back. Appending the same snapshot again adds no binding and does not overwrite the note.

## Agent IDs and report versions

`report_finding` has a new optional parameter; array order is the initial evidence order:

```json
{
  "traffic_refs": [
    {"traffic_id": "real-traffic-id", "role": "baseline", "note": "request of a normal account"},
    {"traffic_id": "another-real-traffic-id", "role": "proof", "note": "reproduction request"}
  ]
}
```

Roles are `baseline` (normal control), `proof` (proof of the finding), `verification` (extra verification) and `supporting` (auxiliary evidence, default). Check the real records with `traffic_search` / `traffic_get` first; domain and time only filter candidates and do not imply which task owns them.

The prompt draws on the [CyberStrikeAI finding reporting tool guidance](https://github.com/RuoJi6/CyberStrikeAI/blob/54d56774b8bd285817d16d48b70a4a5e6e0963f7/internal/app/vulnerability_tools.go), combined with this project's optional binding convention, without a required "reason for no traffic" check. Do not guess IDs, and do not repeat probing just to capture traffic.

The first line of the result is still `finding recorded: <exploration node ID>`; the JSON that follows gives the standalone finding record `finding_id`, the exploration node `finding_node_id` and a binding summary.

- `get_finding_traffic(finding_id)` uses the **standalone finding record ID** and returns the ordered list and `version`; with `binding_id`, `side=request|response`, `offset` and `length` it reads in segments of at most 8192 bytes.
- `finding_id` of `update_finding_report` **still uses the exploration node ID**. Put the version actually read in the new `evidence_version`; if the evidence changes during generation, writing the old version is rejected and you must reread and regenerate.
- Old report calls without a version do not claim to cover existing traffic evidence. After bindings, notes, roles or order change, an existing report is flagged as out of date.

With automatic binding on, `add_hint` / `add_task_hint` can store `traffic_refs` in a single hint or in each element of a batch `hints`. A Planner reporting on someone's behalf can pass `evidence_hint_id` to select the references of the corresponding hint of this task, not of an inherited hint. The system does not guess bindings from domain, time or browsing history. A failed submission creates no partial finding and does not trigger the report early.

For a finding that missed binding, use `bind_finding_traffic(finding_id, traffic_refs)` without registering it again. `list_findings` / `list_task_findings` / `node_detail` / `get_task_node_detail` return explicit `finding_id` and `finding_node_id`; the old `id` keeps its exploration node meaning.

At startup only optional properties are added to old tool schemas, the original default traffic tool bindings are extended to the report Agent, and the binding tool goes to the report Agent by default. Custom bindings, prompts, descriptions and enabled state are kept. The guidance is added uniformly after final tool assembly: the reporting role hands over existing evidence, the report Agent verifies, binds and writes the report. A platform conversation without task context should hand over to the task Agent through a structured hint instead of reporting directly. Existing evidence should be handed over before a task is judged complete; missing traffic does not force waiting. A failed `report_finding` does not trigger the report Agent.

## API

Base path: `/api/exploration/findings/{finding_id}/traffic`, using the standalone finding ID. Existing authentication applies; `context_task` checks task visibility and inherited read-only.

| Method / relative path | Request / response |
| --- | --- |
| `GET` | Ordered summaries, evidence version, version used by the report |
| `POST` | `{"traffic_refs":[...]}` appends a whole batch |
| `PATCH /{binding_id}` | `{"version":1,"role":"proof","note":"note"}` |
| `DELETE /{binding_id}` | `{"version":1}` |
| `PUT /order` | `{"version":1,"binding_ids":["2","1"]}`, must be the complete list |
| `GET /{binding_id}` | Snapshot metadata and bounded body preview |
| `GET /{binding_id}/body` | `side`, `offset`, `length`; `download=1` downloads the full original bytes |

Version/order set conflicts and writes during archiving return `409`; inherited writes `403`; a binding that does not exist or does not belong to the finding `404`; failures reading or verifying traffic/attachments return explicit errors.

## Storage and migration

Idempotent PostgreSQL migration at startup: adds `traffic_evidence_snapshots`, `finding_traffic_bindings`, and `findings.evidence_version` / `report_evidence_version` (default 0). No bindings are guessed from historical text.

A snapshot keeps the original traffic ID, capture time, URL, method, status, request/response headers, body length and SHA-256. Bodies are stored by hash in `<data>/evidence/blobs/<first two>/<hash>.bin`, independent of the cleanable `data/traffic`, and several findings can share snapshots/bodies. Snapshots have no content update API; reading and exporting fail on a checksum mismatch.

The full body is read under the original traffic write lock, including large body blobs and old directory records. Files are persisted and verified first, then one PostgreSQL transaction writes the exploration node, intent relation, finding, snapshots and bindings; the planner is notified only after commit. A failure may leave unreferenced files but no partial business records.

PostgreSQL advisory lock `7337741004` coordinates evidence files and SQL references; the task row lock forbids evidence changes after archiving is queued. Restore holds the evidence lock from installing bodies to committing metadata. Deleting a finding cascades to its bindings.

The cleaner runs hourly and only reclaims unreferenced content not in use, delayed by at least 24 hours. Ordinary traffic cleanup does not touch the evidence directory. When backing up live data, back up both PostgreSQL and `data/evidence`.

## Export and archive

Markdown includes the ordered evidence list and version; JSON includes metadata; CSV adds the count and binding IDs. `md-zip` keeps the finding Markdown and provides:

```text
evidence/<finding_id>/<binding_id>/
  manifest.json
  request.http
  response.http
  request.bin
  response.bin
```

Markdown references the messages through relative links. Copying attachments, hash verification, compression, disk sync and CRC read verification of every ZIP entry finish before the download is sent; a missing/corrupt item fails the whole download. Full attachments keep the original binary bytes.

Archive v3 collects snapshots and bodies by finding binding, independent of the original traffic or domain. Hot data is cleaned only after the package is verified; shared evidence is kept. Restore verifies and installs bodies first, then restores metadata and bindings in a transaction, and can be retried after failure. v1/v2 remain restorable, with the missing new fields set to 0.

## Verification and limits

Set up a separate, fresh PostgreSQL test database for each test package through `ARTEX_PG_DSN`, so leftover task/model fixtures do not trigger background runs. Run the complete tests of the related packages and confirm nothing is skipped for missing configuration:

```sh
# Before each package set ARTEX_PG_DSN to its own test database; a failing explicit config must error.
go test ./<package> -count=1
go test -race -p 1 ./evidence ./db ./agent ./server -run 'TestEvidence|TestFindingTraffic|TestFindingEvidence|TestReportFindingAtomicContract|TestTaskArchive'
```

Frontend verification includes `npx tsc --noEmit`, Biome checks of affected files, a Webpack build and a `NEXT_EXPORT=1` static export. Use a separate cache directory so a running dev server is not overwritten.

Local end-to-end acceptance uses a separate port, controlled HTTP / domain HTTPS targets and a temporary data directory, covering both binding entries, cross-page selection, ordering/notes, error messages, inherited read-only, download, and export after deleting the original traffic, archive, reclaiming hot bodies, restore and hash verification.

The first version uses a global evidence coordination lock; during large bindings/exports or slow attachment downloads other evidence operations may wait. Evidence cannot be fabricated when records or complete bodies are missing. This feature does not change the capture switch and does not handle certificate problems of direct HTTPS access by IP.
