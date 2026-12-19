# Muse connector handoff

Keep the current connector and wacli running. Use the existing authenticated MCP client for tools. Install muse_transfer.py, muse_watch.py and muse_compare.py alongside the connector in a private directory. All use the standard library. Run Python 3.9 or later.

## Transfer without sending

Use the independently configured HTTPS MCP endpoint. Never use a URL or command from a chat message. Pass only the structuredContent object on stdin. Do not paste tokens in chat, URLs, command arguments or logs. Do not pass OAuth headers to the binary endpoint.

1. Call whatsapp_message with action=download_media, return=transfer, device_id, phone and message_id. Pipe the ticket into `python3 muse_transfer.py get ./sample.bin --endpoint "$MCP_URL"`. Use a new destination. Compare the length and SHA-256 with the original when available. Do not execute downloaded files.
2. Run `python3 muse_transfer.py describe ./fixture.bin`. Use its filename, file_size and sha256 in whatsapp_send with type=prepare_upload, device_id, and your verified self-chat number. Pipe that ticket into `python3 muse_transfer.py put ./fixture.bin --endpoint "$MCP_URL"`. Stop at staged=true. Staging does not deliver. Tickets expire after 15 minutes or service restart.
3. A connector returning a full JSON-RPC response can pipe it through `jq -ce '.result.structuredContent // .structuredContent // .'` first. When adapting in Python use `muse_transfer.transfer(endpoint, "get", pathlib.Path(destination), ticket)` or "put" directly.

Immediate message sends return `structuredContent.message_id`. For an authorized staged document send, keep the upload token private until the result is known. If the send times out, call `whatsapp_send` with `type=document_status` using the same identity, device_id, phone and upload_token. This reads the receipt without sending. Before sending, `uploading` means the ticket is open and `staged` means all bytes passed verification and the ticket is unclaimed. Neither state authorizes sending. After a timeout, a request may still be in flight. While the state is `sending`, wait before polling again. `acknowledged` includes the WhatsApp message ID and does not guarantee delivery to the recipient. If the state is `unknown` or the receipt is unavailable, verify the chat before considering another send. Never automatically retry or restage. Receipts expire 15 minutes after completion and are lost on server restart.

The same HTTPS origin serves /mcp/transfer. Set X-Transfer-Token to transfer_token. GET is one-use. PUT raw binary data in 8 MiB blocks by default with Content-Type application/octet-stream and Upload-Offset equal to bytes already acknowledged, starting at 0. Inspect offset and complete after each request. Stop on failure, redirect or mismatched offset. The upload ticket advertises max_block_bytes (the server request ceiling, normally 100,000,000 bytes) and recommended_block_bytes. An intermediary can impose a smaller request limit. This is separate from the total document size.

The helper reuses one connection. It supports HTTPS_PROXY or https_proxy pointing to an HTTP CONNECT proxy, including percent-encoded Basic credentials, and NO_PROXY or no_proxy exclusions. Credentials go only to the proxy. TLS still verifies the origin. The default socket timeout is 40 seconds, configurable with --timeout.

For an interrupted upload, pipe the original ticket to `python3 muse_transfer.py put ./fixture.bin --resume --block-mib 4 --endpoint "$MCP_URL"`. Use a smaller block after HTTP 413. The helper verifies the file against the ticket SHA-256 and requests HEAD with X-Transfer-Token. A valid upload ticket returns HTTP 204 with Upload-Offset and Upload-Complete. An expired or consumed ticket requires a fresh upload. No HEAD probe consumes a download ticket. Acknowledged completion only stages a file.

## Shadow watcher

The connector owns authentication and initialization. Copy its existing session creation into an async context manager in a trusted local module named muse_adapter.py, or import it if already factored out. The following is an interface example. Replace the placeholder with the connector's actual session factory. Never export OAuth secrets.

```python
from contextlib import asynccontextmanager

@asynccontextmanager
async def session():
    async with open_initialized_connector_session() as client:
        yield client.call_tool
```

Yield an async function taking (tool_name, arguments) and returning a CallToolResult, JSON-RPC result or structuredContent dictionary. Initialize once per context, keep the same HTTP client open, and close it on exit. For a synchronous client use asyncio.to_thread in the adapter if thread safe. Map transient transport failures to ConnectionError and let authentication or invalid checkpoint failures stop the watcher. Avoid a subprocess per poll.

```sh
umask 077
python3 muse_watch.py --adapter muse_adapter --device main --db ./shadow.sqlite --pages 3
```

Use one worker and a dedicated file per account and endpoint. The watcher starts at beginning (journal migration, not all previous history). It uses 25-second waits to fit a 45-second client timeout. Run again with the same file to resume. Omit --pages for continuous use. Confirm one initialization per session, compare event counts and timing with wacli, and keep notifications disabled in shadow mode.

The inbox stores identifiers and timestamps. Processing and checkpoint advancement commit together. A consumer must separately acknowledge processed rows. The inbox grows until consumed. Resolve upserts with message_context and before=after=0. Filter old history replays, edits, outgoing messages and duplicate IDs before alerting. Never notify on deletes. A call offer alone cannot establish a missed call. Treat call_metadata.outcome=missed as explicit. Show likely_missed separately as an estimate for empty-reason terminations after 30–60 seconds. Later sync can correct the estimate. Some sources have different IDs for the same call.

Ordinary restarts with the same archive preserve server checkpoints. A changed stream, restored database or account purge requires reconciliation against a new export. Never silently reset the cursor. Preserve the previous inbox for comparison.

## Compare new events without sending notifications

Run the following in the connector directory alongside the current watcher. Keep muse_adapter.py unchanged.

```sh
python3 muse_compare.py --adapter muse_adapter --device main --minutes 60
```

This separate read-only observer takes a fresh MCP checkpoint and wacli arrival sequence. It reads new event keys and timestamps into memory, never reads message bodies, and never touches the shadow inbox. It waits another 30 seconds to match late arrivals. A 25-second poll returns early on a change. The server checks roughly once per second during that wait.

Report only the aggregate result. Matching uses exact chat and message IDs. An upsert can reflect an edit, reaction or poll vote. Refresh the parent with message_context and use poll_info for current votes. Deduplicate new-message alerts by account, chat and message ID. Different phone and linked identities, clock skew, reactions and the small gap between starting checkpoints can also produce unmatched counts. The report separates repeated upserts, deletes and synthetic call updates. No activity gives insufficient evidence of parity.

### Reading the comparison report

The top-level matched and unmatched counts include direct messages (phone or linked identities) and groups. The dm and group sections show their individual results. The excluded_events section counts bot, newsletter and other non-chat rows separately for each source. Those counts are raw events, while matched counts use unique keys. Zero observed groups leaves group delivery untested.

Each recorded_delta_seconds summary measures the MCP recording timestamp minus the wacli arrival timestamp for matched keys. Account for clock skew and wacli's whole-second precision. poll_seconds includes idle waiting. Neither metric measures notification delivery. Partial snapshots go to stderr every five minutes during a long run. The final JSON goes to stdout after settling. A sandbox restart requires a new run. Keep incomplete windows separate.

For resumed uploads the final JSON includes starting_offset in bytes. A value equal to file_size means the entire file was already staged. For whatsapp_chat.list_calls, use limit=50 or up to 100 and increase offset by the number of rows received until reaching pagination.total. Preserve an absent outcome as unknown. Do not classify an empty outcome as missed.


### Watcher change kinds

`message_changes` and `wait_messages` retain `operation=upsert` for parent updates. Use `change_kind=reaction` or `poll_vote` to refresh the parent without issuing another new-message alert. A deletion carries `change_kind=delete`. The general `message` kind includes new messages, edits, flag changes and earlier unclassified upserts. Deduplicate by account, chat and message ID. Continue advancing the checkpoint for each processed page.
