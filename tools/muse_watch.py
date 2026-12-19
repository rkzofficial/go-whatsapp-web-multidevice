"""Shadow the WhatsApp change feed via one authenticated connector session.

The trusted adapter's session() is an async context manager. It initializes
once and yields an async call_tool(name, arguments) callable. The adapter owns
OAuth and transport. No secrets, messages or identifiers are printed.
"""
import argparse
import asyncio
import importlib
import json
import os
from pathlib import Path
import sqlite3
import sys


def connect(path):
    # Create the local inbox privately, even before SQLite creates its journal.
    os.close(os.open(path, os.O_CREAT | os.O_RDWR, 0o600))
    db = sqlite3.connect(path)
    db.executescript("""
        CREATE TABLE IF NOT EXISTS positions (
            device TEXT PRIMARY KEY, checkpoint TEXT NOT NULL);
        CREATE TABLE IF NOT EXISTS inbox (
            device TEXT NOT NULL, stream TEXT NOT NULL, sequence INTEGER NOT NULL,
            event TEXT NOT NULL, PRIMARY KEY(device, stream, sequence));
    """)
    return db


def structured(result):
    if isinstance(result, dict) and "result" in result:
        result = result["result"]
    if isinstance(result, dict):
        if result.get("isError"):
            raise ValueError("tool error")
        page = result.get("structuredContent", result)
    else:
        if getattr(result, "isError", False):
            raise ValueError("tool error")
        page = result.structuredContent
    return page


async def poll(db, device, call_tool, wait=25):
    current = db.execute("SELECT checkpoint FROM positions WHERE device=?", (device,)).fetchone()
    since = current[0] if current else "beginning"
    result = await call_tool("whatsapp_chat", dict(
        device_id=device, action="message_changes", since=since, limit=100, wait_seconds=wait))
    page = structured(result)
    changes, cursor = page["changes"], page["next_checkpoint"]
    if not isinstance(changes, list) or not isinstance(page["has_more"], bool):
        raise ValueError("invalid response")
    if not changes and cursor == since and not page["has_more"]:
        return 0
    stream, sequence = cursor.split(":")
    previous = 0
    if current and since != "beginning":
        old_stream, old_seq = since.split(":")
        if old_stream != stream:
            raise ValueError("stream changed")
        previous = int(old_seq)
    if not stream or (not changes and (page["has_more"] or int(sequence) != 0)):
        raise ValueError("invalid checkpoint")
    with db:
        for change in changes:
            seq = change["sequence"]
            if (type(seq) is not int or seq <= previous or change["operation"] not in ("upsert", "delete")
                    or not change["chat_jid"] or not change["message_id"]):
                raise ValueError("invalid event")
            db.execute("INSERT INTO inbox VALUES(?,?,?,?)",
                       (device, stream, seq, json.dumps(change, separators=(",", ":"))))
            previous = seq
        if int(sequence) != previous:
            raise ValueError("inconsistent checkpoint")
        db.execute("INSERT OR REPLACE INTO positions VALUES(?,?)", (device, cursor))
    return len(changes)


async def watch(factory, db, device, pages=0):
    done = 0
    delay = 1
    while True:
        try:
            async with factory() as call_tool:
                while True:
                    count = await poll(db, device, call_tool)
                    done += 1
                    print(json.dumps(dict(page=done, changes=count)), flush=True)
                    if pages and done >= pages:
                        return
                    delay = 1
        except (OSError, asyncio.TimeoutError):
            print("Transport interrupted. Reconnecting.", file=sys.stderr)
            await asyncio.sleep(delay)
            delay = min(delay * 2, 60)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--adapter", required=True, help="trusted local connector module")
    parser.add_argument("--device", required=True)
    parser.add_argument("--db", required=True, type=Path)
    parser.add_argument("--pages", type=int, default=0, help="0 keeps polling")
    args = parser.parse_args()
    factory = importlib.import_module(args.adapter).session
    db = connect(args.db)
    try:
        asyncio.run(watch(factory, db, args.device, args.pages))
    finally:
        db.close()


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        sys.exit("Watcher stopped (%s). Check adapter, grant and checkpoint. Keep inbox." %
                 type(exc).__name__)
