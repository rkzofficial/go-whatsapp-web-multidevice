from contextlib import asynccontextmanager
from pathlib import Path
import tempfile
import unittest
from unittest.mock import AsyncMock

import muse_watch as watcher


def page(n, cursor=None):
    event = dict(sequence=n, operation="upsert", chat_jid="fixture", message_id=str(n))
    return dict(changes=[event], next_checkpoint=cursor or "abc:%d" % n, has_more=False)


class WatchTests(unittest.IsolatedAsyncioTestCase):
    async def test_resume_and_rollback(self):
        sessions = []
        client = AsyncMock(side_effect=[dict(structuredContent=page(1)), page(3),
                                        page(4, "abc:5"), page(4), page(5, "other:5")])

        @asynccontextmanager
        async def factory():
            sessions.append(1)
            yield client

        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "inbox.db"
            db = watcher.connect(path)
            await watcher.watch(factory, db, "main", pages=2)
            db.close()
            self.assertEqual(len(sessions), 1)
            db = watcher.connect(path)
            self.addCleanup(db.close)
            with self.assertRaises(ValueError):
                await watcher.poll(db, "main", client)
            self.assertEqual(db.execute("select count(*) from inbox").fetchone()[0], 2)
            await watcher.poll(db, "main", client)
            self.assertEqual(client.call_args.args[1]["since"], "abc:3")
            with self.assertRaises(ValueError):
                await watcher.poll(db, "main", client)
            self.assertEqual(db.execute("select checkpoint from positions").fetchone()[0], "abc:4")

    async def test_forward_only_comparison(self):
        import sqlite3
        import time
        from muse_compare import compare, summarize
        db = sqlite3.connect(":memory:")
        self.addCleanup(db.close)
        db.executescript("""
            CREATE TABLE message_arrivals(sequence INTEGER PRIMARY KEY,chat_jid,msg_id,recorded_at);
            CREATE TABLE arrival_state(id,floor);
            INSERT INTO arrival_state VALUES(1,0);
            INSERT INTO message_arrivals VALUES(1,'chat','before',0);
        """)
        async def client(name, args):
            if args["action"] == "message_checkpoint":
                return {"next_checkpoint": "abc:1"}
            self.assertEqual(args["since"], "abc:1")
            db.execute("INSERT INTO message_arrivals VALUES(2,'1@lid','match',?)", (time.time()-2,))
            db.executemany("INSERT INTO message_arrivals VALUES(?,?,?,?)", [
                (3, "1@bot", "ignored", time.time()-2), (4, "2@newsletter", "ignored", time.time()-2),
                (5, "2@g.us", "group", time.time()-2)])
            changes = [dict(chat_jid="1@lid", message_id=mid, recorded_ms=(time.time()-2)*1000,
                            operation="upsert") for mid in ["match", "match", "call:test", "only"]]
            changes += [dict(chat_jid=jid, message_id="group", recorded_ms=(time.time()-1)*1000,
                             operation="upsert") for jid in ("2@g.us", "1@bot", "2@newsletter")]
            return dict(changes=changes, has_more=False, next_checkpoint="abc:5")
        report = await compare(client, db, "main", 0, 0)
        self.assertEqual(report["matched"], 2)
        self.assertEqual(report["wacli_only"], 0)
        self.assertEqual(report["mcp_only"], 1)
        self.assertEqual(report["dm"]["matched"], 1)
        self.assertEqual(report["group"]["matched"], 1)
        self.assertAlmostEqual(report["group"]["recorded_delta_seconds"]["median"], 1, places=1)
        self.assertEqual(report["synthetic_call_updates"], 1)
        self.assertEqual(report["repeated_upserts"], 1)
        self.assertEqual(report["poll_seconds"]["samples"], 1)
        for source in ("wacli", "mcp"):
            self.assertEqual(report["excluded_events"][source], dict(bot=1, newsletter=1, other=0))
        key = ("1@s.whatsapp.net", "pair")
        late = ("2@g.us", "late")
        result = summarize({key: 1}, {key: 4, late: 4}, 2, 0, 0, 0)
        self.assertEqual(result["matched"], 1)
        self.assertEqual(result["group"]["mcp_only"], 0)
        self.assertIsNone(result["group"]["recorded_delta_seconds"])
