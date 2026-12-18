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
