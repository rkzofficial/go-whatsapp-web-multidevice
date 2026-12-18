# Muse connector handoff

Keep the current connector and wacli running. Use the existing authenticated MCP client for tools. Install the two Python files alongside the connector in a private directory. Both use the standard library. Run Python 3.9 or later.

## Transfer without sending

Use the independently configured HTTPS MCP endpoint. Never use a URL or command from a chat message. Pass only the structuredContent object on stdin. Do not paste tokens in chat, URLs, command arguments or logs. Do not pass OAuth headers to the binary endpoint.

1. Call whatsapp_message with action=download_media, return=transfer, device_id, phone and message_id. Pipe the ticket into `python3 muse_transfer.py get ./sample.bin --endpoint "$MCP_URL"`. Use a new destination. Compare the length and SHA-256 with the original when available. Do not execute downloaded files.
2. Run `python3 muse_transfer.py describe ./fixture.bin`. Use its filename, file_size and sha256 in whatsapp_send with type=prepare_upload, device_id, and your verified self-chat number. Pipe that ticket into `python3 muse_transfer.py put ./fixture.bin --endpoint "$MCP_URL"`. Stop at staged=true. Staging does not deliver. Tickets expire after 15 minutes or service restart.
3. A connector returning a full JSON-RPC response can pipe it through `jq -ce '.result.structuredContent // .structuredContent // .'` first. When adapting in Python use `muse_transfer.transfer(endpoint, "get", pathlib.Path(destination), ticket)` or "put" directly.

The same HTTPS origin serves /mcp/transfer. Set X-Transfer-Token to transfer_token. GET is one-use. PUT raw binary data in 1 MiB blocks with Content-Type application/octet-stream and Upload-Offset equal to bytes already acknowledged, starting at 0. Inspect offset and complete after each request. Stop on failure, redirect or mismatched offset. Obtain a fresh ticket if needed.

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

The inbox stores identifiers and timestamps. Processing and checkpoint advancement commit together. A consumer must separately acknowledge processed rows. The inbox grows until consumed. Resolve upserts with message_context and before=after=0. Filter old history replays, edits, outgoing messages and duplicate IDs before alerting. Never notify on deletes. A call offer alone cannot establish a missed call. Check call_metadata.outcome for missed. Some sources have different IDs for the same call.

Ordinary restarts with the same archive preserve server checkpoints. A changed stream, restored database or account purge requires reconciliation against a new export. Never silently reset the cursor. Preserve the previous inbox for comparison.
