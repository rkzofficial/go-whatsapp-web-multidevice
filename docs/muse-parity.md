# Muse and wacli feature parity

The goal is to retire the copy of [wacli v0.28.0](https://github.com/openclaw/wacli/tree/v0.28.0/docs) on Muse's computer. Keep the existing GOWA v10.6.1 pairing, OAuth grants and chat store. A new linked device cannot guarantee recovery of old messages. Keep the original archive until coverage is compared.

## Actions on the muse-v10 branch

Use `whatsapp_chat` with the paired device ID. The following read actions require `whatsapp:read`.

| Action | Usage |
| --- | --- |
| `export_archive` | Omit `chat_jid` to page chronologically through all chats on the selected account. Rows include chat JIDs. Rows include stored reactions when present. |
| `message_edits` | Supply `chat_jid` and `message_id` to page through previously stored revisions, oldest first. |
| `message_checkpoint`, `message_changes` | Save the current position, read subsequent changes or wait for a new one. See below. |
| `lists`, `list_members` | Page through WhatsApp Lists, then pass the exact `label_id` to see explicit chat and message associations. These are partial observations from sync. Dynamic filters and events consumed before migration may be missing. |
| `list_polls`, `poll_info` | List stored polls, optionally by `chat_jid`. Supply both `chat_jid` and `message_id` for poll options, observed counts, individual selections and unknown hashes. |
| `search_messages` | Search all stored chats in one account. Use `starred_only` or `forwarded_only` to search without a text query. |
| `get_messages`, `export_messages` | Supply `chat_jid`. Export returns chronological JSON pages. Use `limit` (default 25, up to 100) and `offset` to collect the rows. |
| `message_context` | Supply `chat_jid` and `message_id`. Both `before` and `after` default to five rows. Set both to zero to retrieve just the anchor. |
| `history_plan` | Preview a page of chats using the same filters as `list_chats`. Each entry is `ready`, `no_local_anchor` or `unsupported_chat`. Only `ready_chat_jids` on the current page can go into backfill. Split into groups of up to 25. |
| `history_gaps` | Find intervals at least `min_gap_seconds` long (default 86400) in one chat. Results include `before_message_id` for the later message. Review before requesting history. Inactivity also produces gaps. |
| `history_coverage` | Check the oldest and newest stored message IDs and timestamps for one chat. Synthetic call records are excluded. A date range cannot establish that every message is present. |
| `list_calls` | Read stored call offers and synced call logs, optionally filtered by `chat_jid`. |
| `list_contacts` | Filter by name or JID using `search` before pagination. |
| `contact_labels` | Find local aliases and tags by `search` or `chat_jid`. Use the returned JID for subsequent calls. |

Search, retrieval and export support `sender_jid` and `message_type` (text, image, audio, ptt, video, document, sticker or call). The archive records star and forwarding metadata when observed. Earlier rows may lack these fields until resynced. A star update arriving before the message is stored can be missed.

The following actions require `whatsapp:manage`.

| Action | Usage |
| --- | --- |
| `set_alias`, `remove_alias`, `add_tag`, `remove_tag` | Supply an individual contact's `chat_jid` and a `label` except when removing the alias. Each account stores its own aliases and tags locally. They do not sync to the phone. |
| `mute`, `unmute` | Supply `chat_jid`. Mute requires `mute_seconds`, where zero means indefinitely. |
| `request_history` | Supply `chat_jid` and optionally `before_message_id` from the same chat. Requests one asynchronous batch older than the selected message. Check the chat again after sync. |
| `backfill_history` | Supply 1–25 explicit `chat_jids`. The server deduplicates chats and processes them sequentially. Each batch requests `count` messages (default 50, up to 500). The defaults are one batch per chat and a ten-second wait per batch. |

Start with a small request and check coverage again afterward. A chat without a stored starting message returns `no_anchor`. A `no_progress` result means no older row arrived during the wait. The phone can still send history later. Keep the total wait within the client's request timeout.

```json
{"action":"backfill_history","device_id":"main","chat_jids":["15550100001@s.whatsapp.net"],"max_batches":2,"wait_seconds":10}
```

The pinned whatsmeow source provides `ParseJID`, `ToNonAD`, `BuildHistorySyncRequest`, `appstate.BuildMute`, `SendAppState`, `events.Star`, `WebMessageInfo.GetStarred`, `ContextInfo.GetIsForwarded` and `ContextInfo.GetForwardingScore`. Test these flows on a paired device before relying on them in Muse.

## Recovery and management workflows

These tools work on the selected device. Use the complete JID returned by a lookup, especially for groups. Choose a recipient explicitly when several candidates match.

| Tool and action | Scope | Behavior |
| --- | --- | --- |
| `whatsapp_chat.resolve_recipient` | read | Supply `search` to match stored chats, phone numbers, names, aliases and tags. Exact matches rank first. The result can contain multiple people or groups. |
| `whatsapp_chat.save_contact` | manage | Supply `phone`, `name`, optional `first_name` and `account_wide=true`. Requires a verified WhatsApp LID. The separate `phonebook=true` flag requests a primary address-book write. A submitted patch still depends on device sync. |
| `whatsapp_chat.wait_messages` | read | Watch full JIDs in `chat_jids` for upserts including edits, with optional `incoming_only`, `since` and `wait_seconds`. Omitting the checkpoint starts at the current position. Use a separate checkpoint per filter. |
| `whatsapp_chat.repair_history` | manage | Use `chat_jid` and `mode=gaps` or `mode=metadata`. Start with `dry_run=true`. Omit it to scan and request the selected windows automatically. |
| `whatsapp_message.backfill_media` | read | Provide one chat in `phone`, optional `message_type`, `limit` and `offset`. Scans stored attachments and processes a page sequentially. Continue until the page is short. The results distinguish saved files, verified cache hits and failures. |
| `whatsapp_message.select_reply` | send | Read `choices` from the incoming message's `context_metadata` JSON. Pass the exact `choice_id`, `phone` and `message_id`. List rows, reply buttons, hydrated template buttons, native quick replies and native single-select rows are supported. External links, calls and payment actions are excluded. |
| `whatsapp_group.create` | manage | Set `community=true` to create a parent, or `community_id` to create a child. Provide a title. Participants are optional for those two modes. Supports `announce`, `locked` and `join_approval`. |
| `whatsapp_chat.prune_groups` | delete_chat | Preview groups older than `days` (default 90) outside joined groups. Execution requires explicit `chat_jids` and `confirm=true`. Rechecks membership unless `include_active=true`. Deletes eligible local history through the age cutoff. Call records are retained. |
| `whatsapp_chat.purge_local` | delete | Preview a single stored message with `chat_jid` and `message_id`. Add `confirm=true` to remove the local row, edits, reactions and poll definition. Future sync can restore it. |

Both local cleanup actions leave WhatsApp, standalone downloaded files and identifier-only journal entries unchanged. Review OAuth grants before exposing cleanup tools.

History repair checks five windows by default. Set `limit`, `offset`, `count`, `wait_seconds` and `min_gap_seconds` as needed. A changed window is evidence of a local update, not a completeness guarantee. A silent primary device can trigger one retry using the verified alternate phone or LID. Older-history backfill can also try the next chronological anchor. Allow for multiple waits per batch. Metadata requests operate before each anchor and cannot recover the newest message without a later anchor. The phone may omit star and forwarding fields. Preserve unknown values in that case. A gap can be ordinary inactivity.

The cache records a path after successful downloads. Every hit requires a matching account, chat, message, plaintext SHA-256 and declared length. Missing or damaged files fall back to WhatsApp. Files without recorded hints or hashes must be downloaded again. Keep adequate disk space for staging, persistent files and history growth.

Protocol checks for these workflows used the pinned `GetUserInfo`, `SendAppState`, `ContactAction`, `ReqCreateGroup`, `GetJoinedGroups`, `GetGroupInfo`, `BuildHistorySyncRequest`, `SourceWebMsg` and waE2E reply message types. Test actual recipient behavior before relying on business-specific interactive responses.

See the [connector handoff](../tools/MUSE.md) for binary transfers and a shadow watcher. The watcher needs an adapter to the existing authenticated connector.

The pinned WhatsApp sources include `call.go`, `events.AppState`, `CallLogRecord`, `GetCallLogMesssage`, `HistorySync.GetCallLogRecords`, `types/jid.go` and `BuildHistorySyncRequest`. Incoming offers, synced logs and message-based logs can arrive independently. The same peer and call ID allow a synced result to update an offer. Other IDs can produce distinct rows. Missing outcomes remain unknown. Full history batches and on-demand batches are processed when supplied.

## Following archive changes

1. Call `whatsapp_chat` with `{"action":"message_checkpoint","device_id":"main"}` before an initial `export_archive`. Save the returned `next_checkpoint` separately for each account.
2. Call `message_changes` with that value as `since`. Use `since=beginning` for all tracked changes since migration. Set `wait_seconds` to 1–60 for a bounded wait when caught up. Omit it for an immediate read.
3. Process the page before saving the next checkpoint. While `has_more` is true, read another page. For `upsert`, fetch the current row with `message_context` and both window sizes set to zero. For `delete`, discard the old key. An identity move appears as a delete followed by an upsert.

The journal orders changes by recording sequence so backfilled messages can have older message times. PostgreSQL sequence numbers can skip values. The feed covers message inserts, deletes and changes to text, sender, time, direction, media type, filename, context, star and forwarding flags. Changed reactions and observed votes publish an upsert for the existing parent message. Attachment path changes alone are omitted. It retains IDs and times after individual deletions without keeping message text. Monitor storage growth. Purging the last account partition clears the journal and invalidates old stream IDs. After restoring a backup, rebuild the consumer's baseline.

## Other MCP tools

| Tool | Action and arguments | OAuth scope |
| --- | --- | --- |
| `whatsapp_message` | `download_media_batch` with one `phone` and 1–25 unique `message_ids` from `get_messages` with `media_only=true`. Processes files sequentially and returns per-item saved paths or failures. Retry failed IDs separately. | `whatsapp:read` and authenticated media access |
| `whatsapp_group` | `community_groups` with the parent `community_id` | `whatsapp:read` |
| `whatsapp_group` | `community_link` with the parent `community_id` and distinct child `group_id`, both full group JIDs | `whatsapp:manage` |
| `whatsapp_group` | `community_unlink` with the same two JIDs | `whatsapp:delete` |
| `whatsapp_user` | `set_avatar` with `content_base64` and optional `filename`, using the existing image validation and JPEG conversion | `whatsapp:manage` |

Poll results reflect successfully decrypted votes observed for known polls and acknowledged local votes. A withdrawal hides that voter and preserves the timestamp to prevent stale replay. Missing secrets, unmapped identities or votes predating local storage can leave incomplete results. The MCP read scope exposes voters and edit history. Review grants before switching builds.

Protocol checks against whatsmeow revision `6986d8707c02` included `group.go` (`GetSubGroups`, `LinkGroup`, `UnlinkGroup`, `SetGroupPhoto`), `appstate.go` and `types/events/appstate.go` (`LabelEdit`, `LabelAssociationChat`, `LabelAssociationMessage`), and `msgsecret.go` (`HashPollOptions`, `DecryptPollVote`, `BuildPollVote`). Tests use synthetic stores and fake transports.

## Search example

Call whatsapp_chat with the following arguments. Omit chat_jid. Matches include stored reactions. Use the chat_jid with get_messages to inspect the conversation.

```json
{"action":"search_messages","device_id":"main","search":"invoice","limit":20,"offset":0,"media_only":true}
```

Results cover stored message text for the selected account only. They include a total and are ordered newest first. Matching uses literal substrings, with database-specific case folding. It does not search attachment contents. Existing get_messages continues to require a chat. Offset pages can shift while new messages arrive.

### Optional SQLite search index

Set `CHAT_STORAGE_FTS5=true` on an FTS5-capable build to enable the trigram index. It defaults to off. Cross-chat searches of at least three characters can use the index to select candidates before checking the substring. Short queries and PostgreSQL use scans. On a synthetic Mac M5 benchmark with 10,000 messages and ten matches for `invoice`, a result page and count took 3.29 ms scanning and 0.17 ms indexed. Real performance depends on the archive and query.

## Direct binary transfer

The [Python helper](../tools/muse_transfer.py) uses the standard library. Run it on the computer holding the file. The endpoint must be a trusted HTTPS MCP URL supplied independently of message content. Verify that the reverse proxy forwards GET and PUT requests to the same instance at the MCP path plus `/transfer`. The helper never needs an OAuth token or account password.

1. Run `python3 tools/muse_transfer.py describe report.pdf`. Add the returned `filename`, `file_size` and `sha256` to a `whatsapp_send` call with `type=prepare_upload`, `phone` and `device_id`.
2. Pipe the result's structuredContent JSON privately to standard input of `python3 tools/muse_transfer.py put report.pdf --endpoint https://example.org/mcp`. This stages the file without delivering it. The helper sends 8 MiB binary blocks by default and the server checks the final SHA-256. Use --resume with the original ticket to continue an interrupted upload. See [connector instructions](../tools/MUSE.md) for proxy and block settings.
3. After confirming the recipient, call `whatsapp_send` with `type=document`, the same phone and device, and `upload_token` set to the ticket's `transfer_token`. This consumes the upload even if sending fails. Check delivery before attempting another send.
4. To receive a file use `whatsapp_message` with `action=download_media`, `return=transfer`, `device_id`, `phone` and `message_id`. Pipe structuredContent privately to `python3 tools/muse_transfer.py get report.pdf --endpoint https://example.org/mcp`. It refuses to overwrite an existing path and reports the downloaded hash.

Immediate message sends return `structuredContent.message_id`. For an authorized staged document send, keep the upload token private until the result is known. If the send times out, call `whatsapp_send` with `type=document_status` using the same identity, device_id, phone and upload_token. This reads the receipt without sending. Before sending, `uploading` means the ticket is open and `staged` means all bytes passed verification and the ticket is unclaimed. Neither state authorizes sending. After a timeout, a request may still be in flight. While the state is `sending`, wait before polling again. `acknowledged` includes the WhatsApp message ID and does not guarantee delivery to the recipient. If the state is `unknown` or the receipt is unavailable, verify the chat before considering another send. Never automatically retry or restage. Receipts expire 15 minutes after completion and are lost on server restart.

Treat each transfer token as a secret. Anyone holding a download ticket can read that one file once until expiration. Tickets expire after 15 minutes or process restart. They do not check OAuth again at byte transfer time. The final send checks authorization, account, slot, subject and recipient. Keep tickets out of URLs, logs, chat transcripts and shell arguments. The client must support passing structured results to a shell privately. This still needs testing in Muse.

For other clients use the returned relative path and `X-Transfer-Token` header. Upload raw blocks via PUT with a decimal `Upload-Offset` starting at zero. The response gives the next offset and completion flag. HEAD with the same upload header returns HTTP 204 with Upload-Offset and Upload-Complete. The ticket reports max_block_bytes and recommended_block_bytes. A stale offset returns HTTP 409 with the current offset. A hash mismatch returns HTTP 422 and discards the file. A GET consumes the ticket even if interrupted. Request a new ticket to retry. Private staging uses unlinked temporary files on Linux. Expiry closes unclaimed uploads. Downloaded media follows the existing store's retention and static access configuration. Check `APP_STATICS_REQUIRE_AUTH` independently.

## Attachment support

| Workflow | Implemented | Remaining verification |
| --- | --- | --- |
| Find text in all chats | `whatsapp_chat.search_messages` under `whatsapp:read` | Compare real query results with the old archive |
| Send a large document | Immediate authenticated `whatsapp_send` with `type=document` and `file_url` stages one private file and uses whatsmeow's reader API | Verify Muse can provide a short-lived URL and preserve the filename |
| Read a large document | Authenticated `whatsapp_message.download_media` with `return=chunk` and a resumable cursor | Verify Muse consumes structured binary data and reconstructs it without placing it in model context |
| Inline send | Removed the MCP library's 4 MiB default | JSON, server, client and per-type limits remain |

[WhatsApp documents file sharing up to 2 GB](https://blog.whatsapp.com/reactions-2gb-file-sharing-512-groups). The disk-backed document paths allow up to 2,147,483,648 bytes. Verify the exact accepted boundary with a consenting test recipient before claiming parity. The pinned whatsmeow revision is `6986d8707c02`. See `UploadReader`, `UploadNewsletterReader`, `cbcutil.EncryptStream` and `DownloadToFile`. Direct downloads and phone re-uploads of chunked or transferred documents use disk. The recovery path authenticates the full encrypted file before calling `cbcutil.DecryptFile` and computing the new plaintext hash. A phone may return a different authenticated copy or no copy. Scheduled sends, native image/video handling and legacy REST limits remain separate. Send large arbitrary files as documents when preserving original bytes matters.

MCP POST handlers have a 30-minute deadline. Client and proxy timeouts can be shorter. Check delivery before retrying a timed-out send. Staging and persistent downloads require free disk space. Measure peak disk usage, concurrent transfers, cleanup and memory before deploying. The current chunk API is a fallback for clients that can assemble data programmatically. Prefer binary transfer when the client can run the helper.

## Command review against wacli v0.28.0

Reviewed the [CLI commands at 60ba4e5](https://github.com/openclaw/wacli/tree/60ba4e5dcc70c884b970ff3d0661cfd1553c0163/cmd/wacli) against the MCP schemas. This is a source comparison. Runtime behavior and individual flags still need validation.

| wacli family | Available in MCP | Gaps or differences |
| --- | --- | --- |
| accounts, auth, sync, doctor, store | Device selection, status, pairing, logout, reconnect and server-managed sync | CLI store maintenance, diagnostics, cleanup and sync health reports have no direct equivalents |
| calls, chats | Incoming offers and synced logs, list, read state, archive, pin and mute | Compare call coverage and chat detail. Local bulk cleanup differs from chat deletion |
| contacts, labels | Search, check, detailed contacts, local aliases, tags and observed WhatsApp Lists | Account contact writes and ranked resolution are supported. OS address-book imports and dynamic List membership are separate |
| history | Page preview, coverage, interval scan, explicit anchor and multi-chat requests | Automatic repair runs on request. Phone history availability determines coverage |
| media | Single downloads, automatic phone retry for expired media, binary transfer and chunks | Page-based automatic backfill and verified offline cache reuse require stored media metadata |
| messages | Search, context, flags, per-chat and account export, edits, history, delete, revoke, forward, reactions and checkpoint polling | Chat-filtered waiting and local removal are available. Some historic flags may remain unknown after refresh |
| send, poll, polls | Text, files, voice, stickers, contacts, location, polls, votes, reactions, status and replies | Poll listing and partial results are available. Validate interactive replies against individual providers. Read stored statuses with get_messages on status@broadcast. Status colors support RGB and ARGB via `ExtendedTextMessage.BackgroundArgb` and `TextArgb`. Fonts use names from `ExtendedTextMessage_FontType` |
| groups, channels | Group settings, participants, invitations, join approvals, photos, channel info, membership and posts | Community creation, linking, listing, unlinking and local group pruning are available. Check channel joins with the intended invite format |
| presence, profile | Typing, paused, subscription, avatar lookup, upload and removal, name, About and business info | Check exact readback of personal profile fields |
| help, docs, version, completion | MCP tool discovery and server metadata | Shell-specific commands stay with the CLI |

## Before switching Muse

1. Compare representative chats against the old archive. Check for missing history, status formats and expired media. Test OAuth grants, refresh, reconnection and MCP discovery on a separate store.
2. Verify large transfers in Muse in both directions. Confirm the agent can handle expiring transfer tickets privately. Check hashes and disk usage. Confirm outgoing actions with the user before sending.
3. Build a pinned image. Stop the service and back up the paired store and configuration before upgrading. The fork migrates SQLite through version 70 and PostgreSQL through version 7. Only one process may use the paired store at a time.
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

Run `python3 -B -m unittest discover -s tools` from the repository root for the helper tests. Fiber tests cover raw block upload and one-time download, expiration, wrong recipients, stale offsets and mismatched hashes. Recovery tests check tamper rejection and disk cleanup.

Fixtures exercise a 50 MiB HTTP source, a 51 MiB reader with fake WhatsApp uploads, an oversized declared length, signed-URL error handling, staged-file cleanup and byte-for-byte reconstruction above 5 MiB. No live message is needed.


### Watcher change kinds

`message_changes` and `wait_messages` retain `operation=upsert` for parent updates. Use `change_kind=reaction` or `poll_vote` to refresh the parent without issuing another new-message alert. A deletion carries `change_kind=delete`. The general `message` kind includes new messages, edits, flag changes and earlier unclassified upserts. Deduplicate by account, chat and message ID. Continue advancing the checkpoint for each processed page.
