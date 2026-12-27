# Collaboration Protocol v1

Endpoint:

`GET /api/v1/pages/{page_id}/collaboration?client_id={uuid}&last_sequence={n}[&ticket={one_time_ticket}]`

Authentication uses OAuth 2.0 Bearer tokens (ADR-0026):

- **Browsers**: Request a 30-second one-time ticket via `POST /api/v1/pages/{page_id}/collaboration/tickets` with `Authorization: Bearer <access_token>` and pass `ticket` as a query parameter on the WebSocket upgrade.
- **CLI / Non-browser clients**: Send `Authorization: Bearer <access_token>` directly on the WebSocket upgrade request.

Development actor headers are restricted to development builds; production configuration rejects that option, and the Go API strips spoofed identity headers.

## Server Messages

1. A JSON `hello` message containing `type`, `document_id`, `page_id`, `base_revision_id`, `current_sequence`, `actor_id`, and `client_id`.
2. An optional binary snapshot frame.
3. Zero or more binary update frames.
4. Live binary updates, JSON `presence` events (cursor validated against the v1 format specified in [Presence](#presence)), `snapshot_saved` messages, and structured `error` messages.

Server binary frame layout:

| Bytes | Value |
| --- | --- |
| `0` | `1` (snapshot) or `2` (update) |
| `1..8` | Unsigned big-endian durable server sequence |
| `9..` | Opaque Yjs payload |

Client update frame layout:

| Bytes | Value |
| --- | --- |
| `0..15` | UUID client update idempotency key |
| `16..` | Opaque Yjs update |

The server never parses Yjs bytes. Submitting the same `(document, client, update)` triple is idempotent; reusing an existing key with different bytes closes the connection.

## Presence

Clients send `{"type":"presence","cursor":{...}}`. The server attaches the authenticated `actor_id`, `actor_username`, `actor_display_name`, optional `actor_email` (local account email), and `client_id`. Only authorized editors in the same page room receive this profile data, and identity fields are never accepted from client payloads.

The cursor format uses version 1 with `anchor` and `head`. Each endpoint carries a stable AST `block_id`, a UTF-16 `offset` (inline atoms occupy one position), and an optional base64-encoded Yjs `relative_position` (up to 256 decoded bytes). Only an empty object is valid before selection. Unknown fields and unversioned selections are rejected. The editor resolves relative positions across concurrent edits and renders named caret and selection decorations; deleted positions disappear.

Presence payloads are capped at 4 KiB and are not persisted. A 10-second heartbeat resends the latest cursor (or an empty cursor object before any selection is made). Clients announce presence immediately upon completing sync; the server skips echoing back to the sender, and remote entries expire after 30 seconds.

## Reconnect

Clients atomically persist the Yjs state, the last contiguous applied server sequence, the WorkingDocument ID, a stable client ID, and unacknowledged updates in IndexedDB, keyed by authenticated Actor and Page. Concurrent local tabs merge their state and pending update sets instead of overwriting each other.

On reconnect, if the client's cursor predates compaction, the server sends the latest snapshot followed by subsequent updates; otherwise it sends only updates after the cursor. Duplicate Yjs updates around the subscribe/recovery race window are expected and safe to apply.

Each local Yjs update retains its client update UUID until the server echoes the persisted payload. Unacknowledged updates stay queued across transient WebSocket drops and browser reloads or restarts, merge with recovered remote updates inside the local `Y.Doc`, and are then resent idempotently. Recovery relies on the saved CRDT state rather than replaying a stale AST draft. Storage failures are surfaced to the user, and only committed local transactions are durable. Opening the editor still requires both the Web application and authentication to be reachable.

## Multiple API Instances

API instances sharing PostgreSQL and the same Redis database broadcast on `anbywiki:collaboration:v1:<redis-db>`. The explicit DB suffix is required because Redis Pub/Sub ignores logical database boundaries. Each instance tags messages with an instance UUID so its own Redis broadcasts are not echoed locally. Slow subscribers and Redis receive/publish errors trigger a disconnect so editors reconnect and recover durable updates rather than silently dropping messages.

Every 10 seconds, each connection also polls PostgreSQL for updates beyond its contiguous sequence, covering the rare crash window between transaction commit and Pub/Sub publish. Recovery reads document metadata, snapshot, and updates inside a single `REPEATABLE READ`, read-only transaction so concurrent snapshot compaction cannot hide an update. Live sequence gaps force clients to reconnect. Sticky sessions are not required; ephemeral presence is restored by the next heartbeat after reconnect.

## Snapshot and Compaction

After 100 durable updates—and only when no local update is awaiting an echo—the browser sends:

`{"type":"snapshot","up_to_sequence":100,"state":"<base64 Yjs state>","compact":true}`

The authenticated service stores up to 16 MiB of opaque Yjs state and deletes covered updates in the same transaction, then broadcasts `{"type":"snapshot_saved","up_to_sequence":100}`. Any reconnecting client whose cursor predates that sequence receives the snapshot followed by newer updates. Snapshot bytes and document content are never logged.

## Publish CAS

An HTTP publish carrying `working_document_id` must also provide the durable `expected_sequence` from which the browser materialized `ast`. The API locks both the Page and the WorkingDocument in one transaction and rejects any sequence mismatch with HTTP 409 before creating a Revision or rebasing the document.
