# Muse and wacli feature parity

The goal is to retire the copy of [wacli v0.28.0](https://github.com/openclaw/wacli/tree/v0.28.0/docs) on Muse's computer. Keep the existing GOWA v10.6.1 pairing, OAuth grants and chat store. A new linked device cannot guarantee recovery of old messages. Keep the original archive until coverage is compared.

## Delivery order

1. **Search the archive.** Add a read-only action across chats in one account. Test duplicate message IDs, device isolation, literal text, paging, sender direction, date and media filters. Add exact sender, file type, context around a message, and chronological export next. Benchmark before adding SQLite FTS5 with a migration, index maintenance and a PostgreSQL alternative.
2. **Move attachments.** Target WhatsApp's own file support without a separate MCP file ceiling. Keep memory bounded through disk-backed transfer. Check both directions against WhatsApp and Muse independently. For larger private downloads and uploads, test what Muse can fetch and upload, then add expiring, single-file transfers with authorization, size checks, cleanup and no credentials in logs. Check file hashes with synthetic PDF, image and voice fixtures. Avoid returning tens of megabytes of base64 to the model.
3. **Check sync coverage.** Expose oldest and latest stored timestamps per chat, gaps and sync status. Build bounded backfill on request_history, with deduplication, progress and a stop condition when the phone returns no older data. Verify the existing expired-media recovery against a paired test device. Compare selected chats against the old archive before retiring it.
4. **Fill daily workflow gaps.** Expose existing call records, contact lookup and aliases, starred and forwarded filters where metadata exists, mute controls and any missing status formats after checking existing status@broadcast support. Map each action to a least-privilege OAuth scope. Test rejected grants and require explicit approval in Muse for outgoing actions. Verify protocol support before promising new event fields.
5. **Qualify a release.** Build a pinned amd64 image. Test discovery and scoped calls on a separate synthetic store. Back up the stopped production store and configuration before switching images. Never run two processes on the paired store. Verify OAuth refresh, reconnection and actual Muse behavior. Roll back with the original image and matching snapshot if needed.

## Search example

Call whatsapp_chat with the following arguments. Omit chat_jid. Use the chat_jid on a match with get_messages to inspect the conversation and reactions.

```json
{"action":"search_messages","device_id":"main","search":"invoice","limit":20,"offset":0,"media_only":true}
```

Results cover stored message text for the selected account only. They include a total and are ordered newest first. This is a substring scan, with database-specific case folding. It does not search attachment contents. Existing get_messages continues to require a chat. Offset pages can shift while new messages arrive.

## First implementation on muse-v10

| Workflow | Implemented | Remaining verification |
| --- | --- | --- |
| Find text in all chats | `whatsapp_chat.search_messages` under `whatsapp:read` | Compare real query results with the old archive |
| Send a large document | Immediate authenticated `whatsapp_send` with `type=document` and `file_url` stages one private file and uses whatsmeow's reader API | Verify Muse can provide a short-lived URL and preserve the filename |
| Read a large document | Authenticated `whatsapp_message.download_media` with `return=chunk` and a resumable cursor | Verify Muse consumes structured binary data and reconstructs it without placing it in model context |
| Inline send | Removed the MCP library's 4 MiB default | JSON, server, client and per-type limits remain |

[WhatsApp documents file sharing up to 2 GB](https://blog.whatsapp.com/reactions-2gb-file-sharing-512-groups). The disk-backed document paths allow up to 2,147,483,648 bytes. Verify the exact accepted boundary with a consenting test recipient before claiming parity. The pinned whatsmeow revision is `6986d8707c02`. See `UploadReader`, `UploadNewsletterReader`, `cbcutil.EncryptStream` and `DownloadToFile`. Direct downloads use the disk path. Expired media recovery, scheduled sends, native image/video handling and legacy REST limits remain separate. Send large arbitrary files as documents when preserving original bytes matters.

MCP POST handlers have a 30-minute deadline. Client and proxy timeouts can be shorter. Check delivery before retrying a timed-out send. Staging and persistent downloads require free disk space. Measure peak disk usage, concurrent transfers, cleanup and memory before deploying. The current chunk API is a fallback for clients that can assemble data programmatically. A direct transfer path is preferable for multi-gigabyte files.

### Local checks

Run from `src/` with Go 1.27.5, FFmpeg with WebP support, cwebp and webpmux.

```sh
go test ./...
go vet ./...
go build -o /tmp/gowa-muse .
```

Fixtures exercise a 50 MiB HTTP source, a 51 MiB reader with fake WhatsApp uploads, an oversized declared length, signed-URL error handling, staged-file cleanup and byte-for-byte reconstruction above 5 MiB. No live message is needed.
