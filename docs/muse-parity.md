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
