# Muse and wacli feature parity

The goal is to retire the copy of [wacli v0.28.0](https://github.com/openclaw/wacli/tree/v0.28.0/docs) on Muse's computer. Keep the existing GOWA v10.6.1 pairing, OAuth grants and chat store. A new linked device cannot guarantee recovery of old messages. Keep the original archive until coverage is compared.

## Actions on the muse-v10 branch

Use `whatsapp_chat` with the paired device ID. The following read actions require `whatsapp:read`.

| Action | Usage |
| --- | --- |
| `search_messages` | Search all stored chats in one account. Use `starred_only` or `forwarded_only` to search without a text query. |
| `get_messages`, `export_messages` | Supply `chat_jid`. Export returns chronological JSON pages. Use `limit` (default 25, up to 100) and `offset` to collect the rows. |
| `message_context` | Supply `chat_jid` and `message_id`. Both `before` and `after` default to five rows. Set both to zero to retrieve just the anchor. |
| `history_coverage` | Check the oldest and newest stored message IDs and timestamps for one chat. Synthetic call records are excluded. A date range cannot establish that every message is present. |
| `list_calls` | Read stored incoming call records, optionally filtered by `chat_jid`. |
| `list_contacts` | Filter by name or JID using `search` before pagination. |
| `contact_labels` | Find local aliases and tags by `search` or `chat_jid`. Use the returned JID for subsequent calls. |

Search, retrieval and export support `sender_jid` and `message_type` (text, image, audio, ptt, video, document, sticker or call). The archive records star and forwarding metadata when observed. Earlier rows may lack these fields until resynced. A star update arriving before the message is stored can be missed.

The following actions require `whatsapp:manage`.

| Action | Usage |
| --- | --- |
| `set_alias`, `remove_alias`, `add_tag`, `remove_tag` | Supply an individual contact's `chat_jid` and a `label` except when removing the alias. Each account stores its own aliases and tags locally. They do not sync to the phone. |
| `mute`, `unmute` | Supply `chat_jid`. Mute requires `mute_seconds`, where zero means indefinitely. |
| `backfill_history` | Supply 1–25 explicit `chat_jids`. The server deduplicates chats and processes them sequentially. Each batch requests `count` messages (default 50, up to 500). The defaults are one batch per chat and a ten-second wait per batch. |

Start with a small request and check coverage again afterward. A chat without a stored starting message returns `no_anchor`. A `no_progress` result means no older row arrived during the wait. The phone can still send history later. Keep the total wait within the client's request timeout.

```json
{"action":"backfill_history","device_id":"main","chat_jids":["15550100001@s.whatsapp.net"],"max_batches":2,"wait_seconds":10}
```

The pinned whatsmeow source provides `ParseJID`, `ToNonAD`, `BuildHistorySyncRequest`, `appstate.BuildMute`, `SendAppState`, `events.Star`, `WebMessageInfo.GetStarred`, `ContextInfo.GetIsForwarded` and `ContextInfo.GetForwardingScore`. Test these flows on a paired device before relying on them in Muse.

## Search example

Call whatsapp_chat with the following arguments. Omit chat_jid. Use the chat_jid on a match with get_messages to inspect the conversation and reactions.

```json
{"action":"search_messages","device_id":"main","search":"invoice","limit":20,"offset":0,"media_only":true}
```

Results cover stored message text for the selected account only. They include a total and are ordered newest first. Matching uses literal substrings, with database-specific case folding. It does not search attachment contents. Existing get_messages continues to require a chat. Offset pages can shift while new messages arrive.

### Optional SQLite search index

Set `CHAT_STORAGE_FTS5=true` on an FTS5-capable build to enable the trigram index. It defaults to off. Cross-chat searches of at least three characters can use the index to select candidates before checking the substring. Short queries and PostgreSQL use scans. On a synthetic Mac M5 benchmark with 10,000 messages and ten matches for `invoice`, a result page and count took 3.29 ms scanning and 0.17 ms indexed. Real performance depends on the archive and query.

## Attachment support

| Workflow | Implemented | Remaining verification |
| --- | --- | --- |
| Find text in all chats | `whatsapp_chat.search_messages` under `whatsapp:read` | Compare real query results with the old archive |
| Send a large document | Immediate authenticated `whatsapp_send` with `type=document` and `file_url` stages one private file and uses whatsmeow's reader API | Verify Muse can provide a short-lived URL and preserve the filename |
| Read a large document | Authenticated `whatsapp_message.download_media` with `return=chunk` and a resumable cursor | Verify Muse consumes structured binary data and reconstructs it without placing it in model context |
| Inline send | Removed the MCP library's 4 MiB default | JSON, server, client and per-type limits remain |

[WhatsApp documents file sharing up to 2 GB](https://blog.whatsapp.com/reactions-2gb-file-sharing-512-groups). The disk-backed document paths allow up to 2,147,483,648 bytes. Verify the exact accepted boundary with a consenting test recipient before claiming parity. The pinned whatsmeow revision is `6986d8707c02`. See `UploadReader`, `UploadNewsletterReader`, `cbcutil.EncryptStream` and `DownloadToFile`. Direct downloads use the disk path. Expired media recovery, scheduled sends, native image/video handling and legacy REST limits remain separate. Send large arbitrary files as documents when preserving original bytes matters.

MCP POST handlers have a 30-minute deadline. Client and proxy timeouts can be shorter. Check delivery before retrying a timed-out send. Staging and persistent downloads require free disk space. Measure peak disk usage, concurrent transfers, cleanup and memory before deploying. The current chunk API is a fallback for clients that can assemble data programmatically. A direct transfer path is preferable for multi-gigabyte files.

## Before switching Muse

1. Compare representative chats against the old archive. Check for missing history, status formats and expired media. Test OAuth grants, refresh, reconnection and MCP discovery on a separate store.
2. Verify large transfers in Muse in both directions. A direct private upload and download workflow with expiring links remains open. Check hashes and disk usage. Confirm outgoing actions with the user before sending.
3. Build a pinned image. Stop the service and back up the paired store and configuration before upgrading. The fork migrates SQLite through version 66 and PostgreSQL through version 3. Only one process may use the paired store at a time.
4. To remove the optional index, start the FTS5-capable fork with the setting disabled. For a full rollback restore the original image and matching pre-upgrade snapshot together.

## Local checks

Run from `src/` with Go 1.27.5, FFmpeg with WebP support, cwebp and webpmux.

```sh
# Set GOWA_TEST_POSTGRES_URI to a disposable test database for PostgreSQL coverage.
go test -tags sqlite_fts5 ./...
go vet -tags sqlite_fts5 ./...
go build -tags sqlite_fts5 -o /tmp/gowa-muse .
go test -tags sqlite_fts5 ./infrastructure/chatstorage -run TestMuseTrigram -bench BenchmarkMuseArchive -benchtime=400ms
```

Fixtures exercise a 50 MiB HTTP source, a 51 MiB reader with fake WhatsApp uploads, an oversized declared length, signed-URL error handling, staged-file cleanup and byte-for-byte reconstruction above 5 MiB. No live message is needed.
