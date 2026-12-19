"""Compare new wacli arrivals and MCP upserts in memory. Print aggregates only."""
import argparse
import asyncio
from contextlib import closing
import importlib
import json
from pathlib import Path
import sqlite3
from statistics import median
import sys
import time

from muse_watch import structured


def category(jid):
    server = jid.rpartition("@")[2]
    if server in ("s.whatsapp.net", "lid"):
        return "dm"
    if server == "g.us":
        return "group"
    return server if server in ("bot", "newsletter") else "other"


def timing(values):
    if not values:
        return None
    return dict(samples=len(values), min=round(min(values), 3),
                median=round(median(values), 3), max=round(max(values), 3))


def summarize(cli, mcp, cutoff, calls, repeats, deletes):
    # Allow late arrivals to match, but ignore new pairs first seen during drain.
    first = {k for k in cli if cli[k] < cutoff} | {k for k in mcp if mcp[k] < cutoff}

    def stats(keys):
        both = keys & cli.keys() & mcp.keys()
        return dict(matched=len(both), wacli_only=len(keys - mcp.keys()),
                    mcp_only=len(keys - cli.keys()),
                    recorded_delta_seconds=timing([mcp[k] - cli[k] for k in both]))

    report = stats(first)
    report.update(synthetic_call_updates=calls, repeated_upserts=repeats, deletes=deletes)
    for kind in ("dm", "group"):
        report[kind] = stats({key for key in first if category(key[0]) == kind})
    return report


async def compare(client, db, device, seconds, settle, progress_seconds=0):
    async def call(action, **fields):
        return structured(await client("whatsapp_chat", dict(action=action, device_id=device, **fields)))

    cursor = (await call("message_checkpoint"))["next_checkpoint"]
    if not cursor:
        raise ValueError("missing checkpoint")
    high = db.execute("SELECT COALESCE(MAX(sequence),0) FROM message_arrivals").fetchone()[0]
    start = time.time()
    cutoff = start + seconds
    cli, mcp = {}, {}
    calls = repeats = deletes = 0
    excluded = {source: dict(bot=0, newsletter=0, other=0) for source in ("wacli", "mcp")}
    polls = []
    next_report = start + progress_seconds

    def eligible(source, jid, at):
        kind = category(jid)
        if kind in ("dm", "group"):
            return True
        if at < cutoff:
            excluded[source][kind] += 1
        return False

    def report():
        result = summarize(cli, mcp, cutoff, calls, repeats, deletes)
        result.update(excluded_events=excluded, poll_seconds=timing(polls))
        return result

    while True:
        left = cutoff + settle - time.time()
        before = time.monotonic()
        page = await call("message_changes", since=cursor, limit=100, wait_seconds=max(0, min(25, int(left))))
        polls.append(time.monotonic() - before)
        cursor = page["next_checkpoint"]
        if db.execute("SELECT floor FROM arrival_state WHERE id=1").fetchone()[0] > high:
            raise ValueError("arrival window expired")
        for seq, jid, mid, at in db.execute(
                "SELECT sequence,chat_jid,msg_id,recorded_at FROM message_arrivals WHERE sequence>? ORDER BY sequence",
                (high,)):
            high = seq
            if eligible("wacli", jid, at):
                cli.setdefault((jid, mid), at)
        for event in page["changes"]:
            key = event["chat_jid"], event["message_id"]
            at = event["recorded_ms"] / 1000
            if not eligible("mcp", key[0], at):
                continue
            if event["operation"] == "delete":
                deletes += 1
            elif key[1].startswith("call:"):
                calls += 1
            else:
                repeats += int(key in mcp)
                mcp.setdefault(key, at)
        if progress_seconds and time.time() >= next_report and time.time() < cutoff:
            print(json.dumps({"partial": report()}), file=sys.stderr, flush=True)
            next_report = time.time() + progress_seconds
        if time.time() >= cutoff + settle and not page["has_more"]:
            break
        if left < 1 and not page["has_more"]:
            await asyncio.sleep(max(0, left))
    return report()


async def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--adapter", required=True)
    parser.add_argument("--device", required=True)
    parser.add_argument("--minutes", type=int, default=60)
    parser.add_argument("--wacli", type=Path, default=Path.home()/".local/state/wacli/wacli.db")
    args = parser.parse_args()
    if args.minutes <= 0 or args.wacli.resolve().name != "wacli.db":
        parser.error("Expected positive minutes and wacli.db")
    uri = args.wacli.resolve(strict=True).as_uri() + "?mode=ro"
    with closing(sqlite3.connect(uri, uri=True)) as db:
        async with importlib.import_module(args.adapter).session() as client:
            report = await compare(client, db, args.device, args.minutes * 60, 30, progress_seconds=300)
            print(json.dumps(report))


if __name__ == "__main__":
    try:
        asyncio.run(main())
    except Exception as exc:
        sys.exit("Comparison stopped (%s). No results committed." % type(exc).__name__)
