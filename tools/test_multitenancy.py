"""Offline integration rehearsal. Pass GOWA_TEST_BINARY built from src.
Only localhost, temporary credentials, empty stores and disconnected slots.
"""

import base64
import hashlib
import http.client
import json
import os
import pathlib
import re
import secrets
import shutil
import socket
import sqlite3
import subprocess
import tempfile
import time
import unittest
import urllib.parse as url

ORIGIN = "https://portal.example"
BINARY = os.environ.get("GOWA_TEST_BINARY")


@unittest.skipUnless(BINARY, "set GOWA_TEST_BINARY to the staging binary")
class Shared(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = pathlib.Path(tmp.name)
        self.password = secrets.token_urlsafe(24)
        self.binary = os.path.abspath(BINARY)
        with socket.socket() as s:
            s.bind(("127.0.0.1", 0))
            self.port = s.getsockname()[1]
        self.env = {
            "PATH": os.environ["PATH"],
            "HOME": tmp.name,
            "APP_HOST": "127.0.0.1",
            "APP_PORT": str(self.port),
            "APP_BASIC_AUTH": "owner:" + self.password,
            "APP_STATICS_REQUIRE_AUTH": "true",
            "APP_UI_ENABLED": "false",
            "MCP_OAUTH_ENABLED": "true",
            "MCP_OAUTH_ISSUER_URL": ORIGIN,
        }
        self.process = None
        self.addCleanup(self.stop)
        self.basic = (
            "Basic " + base64.b64encode(("owner:" + self.password).encode()).decode()
        )

    def start(self):
        self.process = subprocess.Popen(
            [self.binary, "rest"],
            cwd=self.root,
            env=self.env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        for _ in range(120):
            self.assertIsNone(self.process.poll(), "server exited during startup")
            try:
                self.request("/health")
                return
            except OSError:
                time.sleep(0.1)
        self.fail("server not ready")

    def stop(self):
        if self.process and self.process.poll() is None:
            self.process.terminate()
            self.process.wait(25)

    def request(self, path, body=None, headers=None, status=200, cookies=None):
        h = dict(headers or {})
        if cookies is not None:
            h["Cookie"] = "; ".join(k + "=" + v for k, v in cookies.items())
            if body is not None:
                h.setdefault("Origin", ORIGIN)
                h["X-CSRF-Token"] = cookies.get("__Host-gowa-csrf", "")
        if isinstance(body, dict):
            body = url.urlencode(body)
            h["Content-Type"] = "application/x-www-form-urlencoded"
        elif body is not None:
            h["Content-Type"] = "application/json"
        c = http.client.HTTPConnection("127.0.0.1", self.port, timeout=12)
        try:
            c.request("GET" if body is None else "POST", path, body, h)
            r = c.getresponse()
            raw = r.read()
            self.assertEqual(r.status, status, path)
            if getattr(self, "unified", False) and status == 401 and path != "/mcp":
                self.assertIsNone(r.getheader("WWW-Authenticate"))
            if cookies is not None:
                for k, v in r.getheaders():
                    if k.lower() == "set-cookie":
                        self.assertTrue(
                            {
                                "secure",
                                "httponly",
                                "samesite=strict",
                                "path=/",
                            }.issubset(
                                {attr.strip() for attr in v.lower().split(";")[1:]}
                            )
                        )
                        name, value = v.split(";")[0].split("=", 1)
                        cookies[name] = value
            if r.status == 302:
                return url.parse_qs(url.urlsplit(r.getheader("Location")).query)[
                    "code"
                ][0]
            return (
                json.loads(raw)
                if raw and "application/json" in r.getheader("Content-Type", "")
                else raw
            )
        finally:
            c.close()

    def oauth(self, login, password, slot):
        redirect = "https://agent.example/callback"
        client = self.request(
            "/oauth/register",
            json.dumps(
                {
                    "client_name": "Fixture",
                    "redirect_uris": [redirect],
                    "application_type": "web",
                    "token_endpoint_auth_method": "none",
                }
            ),
            status=201,
        )["client_id"]
        verifier = secrets.token_urlsafe(48)
        challenge = (
            base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest())
            .rstrip(b"=")
            .decode()
        )
        args = {
            "client_id": client,
            "response_type": "code",
            "redirect_uri": redirect,
            "code_challenge": challenge,
            "code_challenge_method": "S256",
            "resource": ORIGIN + "/mcp",
        }
        page = self.request(
            "/oauth/authorize", dict(args, username=login, password=password)
        )
        ticket = re.search(rb'name="consent_token" value="([^"]+)"', page)[1].decode()
        if slot == "main":
            self.assertNotIn(b"owner-slot", page)
            self.assertNotIn(b'name="all_devices"', page)
            self.request(
                "/oauth/authorize",
                dict(
                    args,
                    consent_token=ticket,
                    grant_scope="whatsapp:read",
                    grant_device="owner-slot",
                    username="owner",
                ),
                status=400,
            )
        code = self.request(
            "/oauth/authorize",
            dict(
                args,
                consent_token=ticket,
                grant_scope="whatsapp:read",
                grant_device=slot,
            ),
            status=302,
        )
        tokens = self.request(
            "/oauth/token",
            {
                "grant_type": "authorization_code",
                "client_id": client,
                "code": code,
                "code_verifier": verifier,
                "redirect_uri": redirect,
            },
        )
        return client, tokens

    def status(self, tokens, slot, expected=200, action="status", **kwargs):
        body = {
            "jsonrpc": "2.0",
            "id": 1,
            "method": "tools/call",
            "params": {
                "name": "whatsapp_app" if action == "status" else "whatsapp_chat",
                "arguments": dict(action=action, device_id=slot, **kwargs),
            },
        }
        r = self.request(
            "/mcp",
            json.dumps(body),
            {
                "Authorization": "Bearer " + tokens["access_token"],
                "Accept": "application/json, text/event-stream",
                "Idempotency-Key": "same-fixture-key",
                "X-Internal-Grant": "whatsapp:send device:owner-slot",
            },
            expected,
        )
        if expected == 200:
            return r["result"]

    def stream(self, jar, path="/portal/events"):
        sock = socket.create_connection(("127.0.0.1", self.port), timeout=8)
        self.addCleanup(sock.close)
        key = base64.b64encode(os.urandom(16)).decode()
        cookie = "; ".join(k + "=" + v for k, v in jar.items())
        sock.sendall(
            (
                f"GET {path} HTTP/1.1\r\nHost: portal.example\r\nOrigin: {ORIGIN}\r\nCookie: {cookie}\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n\r\n"
            ).encode()
        )
        reader = sock.makefile("rb")
        self.addCleanup(reader.close)
        self.assertTrue(reader.readline().startswith(b"HTTP/1.1 101"))
        while reader.readline().strip():
            pass
        if path.startswith("/ws"):
            return reader
        header = reader.read(2)
        self.assertEqual(header[0], 129)
        self.assertEqual(
            json.loads(reader.read(header[1])), {"connected": False, "linked": False}
        )
        return reader

    def test_upgrade_and_isolation(self):
        candidate = self.binary
        self.binary = os.environ.get("GOWA_BASELINE_BINARY", candidate)
        baseline = self.binary
        self.start()
        self.request(
            "/devices",
            json.dumps({"device_id": "owner-slot"}),
            {"Authorization": self.basic},
        )
        client, old = self.oauth("owner", self.password, "owner-slot")
        self.assertFalse(
            self.status(old, "owner-slot")["structuredContent"]["is_logged_in"]
        )
        checkpoint = self.status(old, "owner-slot", action="message_checkpoint")[
            "structuredContent"
        ]["next_checkpoint"]
        self.stop()
        original = self.env.copy()
        snapshot = tempfile.TemporaryDirectory()
        self.addCleanup(snapshot.cleanup)
        rollback = pathlib.Path(snapshot.name) / "owner"
        shutil.copytree(self.root, rollback)
        self.binary = candidate
        if os.getenv("GOWA_TEST_EMPTY_REGISTRY_URI"):
            self.env["GOWA_SHARED_DATABASE"] = os.environ[
                "GOWA_TEST_EMPTY_REGISTRY_URI"
            ]
        self.env.update(GOWA_SHARED_OWNER="owner", GOWA_SHARED_SLOTS="owner-slot")

        def init(*flags):
            subprocess.run(
                [self.binary, "tenant-init", *flags],
                env=self.env,
                cwd=self.root,
                check=True,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
                timeout=15,
            )

        init()
        self.assertFalse((self.root / "storages/workspaces").exists())
        init("--apply")
        self.start()
        self.assertFalse(
            self.status(old, "owner-slot")["structuredContent"]["is_logged_in"]
        )
        rotated = self.request(
            "/oauth/token",
            {
                "grant_type": "refresh_token",
                "client_id": client,
                "refresh_token": old["refresh_token"],
            },
        )
        self.assertEqual(
            self.status(rotated, "owner-slot", action="message_checkpoint")[
                "structuredContent"
            ]["next_checkpoint"],
            checkpoint,
        )
        self.unified = True
        admin = {}
        self.assertIn(b"Welcome back", self.request("/", cookies=admin))
        browser = {"Sec-Fetch-Site": "same-origin"}
        for path in ("/index.html", "/devices", "/statics/media/missing"):
            self.request(path, headers=browser, status=401)
        self.request("/devices", headers={"Authorization": self.basic})
        self.request("/portal", cookies=admin)
        self.request(
            "/portal/login",
            {"login": "owner", "password": self.password},
            cookies=admin,
            status=204,
        )
        self.request(
            "/portal/admin",
            {"action": "invite", "login": "blocked"},
            {"Origin": "https://other.example"},
            403,
            admin,
        )
        for path in ("/index.html", "/devices", "/app/info"):
            self.request(path, headers=browser, cookies=admin)
            self.request(
                path, headers={"Sec-Fetch-Site": "same-site"}, cookies=admin, status=403
            )
        self.request(
            "/statics/media/missing", headers=browser, cookies=admin, status=404
        )
        self.request(
            "/devices",
            {},
            headers={"Origin": "https://other.example"},
            cookies=admin,
            status=403,
        )
        guests = []
        stores = set()
        for login in ("alice", "bob"):
            password = secrets.token_urlsafe(22)
            ticket = self.request(
                "/portal/admin", {"action": "invite", "login": login}, cookies=admin
            )["invite"]
            jar = {}
            self.request("/portal", cookies=jar)
            self.request(
                "/portal/enroll",
                {"login": login, "invite": ticket, "password": password},
                cookies=jar,
                status=204,
            )
            self.request(
                "/portal/login",
                {"login": login, "password": password},
                cookies=jar,
                status=204,
            )
            self.assertEqual(self.request("/portal/me", cookies=jar)["login"], login)
            self.request(
                "/portal/admin",
                {"action": "disable", "login": "owner"},
                cookies=jar,
                status=403,
            )
            self.request("/devices", cookies=jar, status=401)
            for path in ("/index.html", "/devices", "/statics/media/missing", "/ws"):
                self.request(
                    path,
                    headers={**browser, "Authorization": self.basic},
                    cookies=jar,
                    status=401,
                )
            self.assertFalse(self.request("/portal/status", cookies=jar)["linked"])
            self.request("/portal/status?device_id=owner-slot", cookies=jar, status=400)
            cid, token = self.oauth(login, password, "main")
            self.assertTrue(self.status(token, "owner-slot")["isError"])
            self.assertFalse(
                self.status(token, "main")["structuredContent"]["is_connected"]
            )
            guests.append((jar, cid, token))
            all_stores = set(
                (self.root / "storages/workspaces").glob("*/storages/chatstorage.db")
            )
            (db_path,) = all_stores - stores
            stores = all_stores
            db = sqlite3.connect(db_path)
            try:
                with db:
                    db.execute(
                        """INSERT INTO messages(id,chat_jid,device_id,sender,content,timestamp,filename,media_type,url)
                       VALUES ('same-id','fixture@g.us','main','fixture',?,CURRENT_TIMESTAMP,'same.pdf','document','')""",
                        ("marker-" + login,),
                    )
            finally:
                db.close()
        for i, (_, _, tokens) in enumerate(guests):
            result = self.status(
                tokens, "main", action="search_messages", search="marker"
            )
            self.assertIn("marker-" + ("alice", "bob")[i], json.dumps(result))
            self.assertNotIn("marker-" + ("bob", "alice")[i], json.dumps(result))
        self.assertNotIn(
            "marker-",
            json.dumps(
                self.status(
                    rotated, "owner-slot", action="search_messages", search="marker"
                )
            ),
        )
        self.assertEqual(
            len(
                list(
                    (self.root / "storages/workspaces").glob(
                        "*/storages/chatstorage.db"
                    )
                )
            ),
            2,
        )
        stream = self.stream(guests[0][0])
        self.request(
            "/portal/admin", {"action": "disable", "login": "alice"}, cookies=admin
        )
        self.assertIn(stream.read(1), [b"", b"\x88"])
        jar, cid, token = guests[0]
        self.status(token, "main", 401)
        self.request("/portal/status", cookies=jar, status=403)
        self.request(
            "/oauth/token",
            {
                "grant_type": "refresh_token",
                "client_id": cid,
                "refresh_token": token["refresh_token"],
            },
            status=400,
        )
        self.assertFalse(
            self.status(guests[1][2], "main")["structuredContent"]["is_connected"]
        )
        self.assertFalse(
            self.status(rotated, "owner-slot")["structuredContent"]["is_connected"]
        )
        self.stop()
        self.start()
        self.assertFalse(
            self.status(guests[1][2], "main")["structuredContent"]["is_connected"]
        )
        self.assertFalse(
            self.status(rotated, "owner-slot")["structuredContent"]["is_connected"]
        )

        self.request(
            "/portal/admin", {"action": "revoke", "login": "bob"}, cookies=admin
        )
        self.status(guests[1][2], "main", 401)
        owner_ws = self.stream(admin, "/ws?device_id=owner-slot")
        stale = admin.copy()
        self.request("/portal/signout", {}, cookies=admin, status=204)
        self.request("/devices", headers=browser, cookies=stale, status=401)
        self.assertIn(owner_ws.read(1), [b"", b"\x88"])
        self.stop()
        self.env = original
        refusal = subprocess.run(
            [candidate, "rest"],
            check=False,
            cwd=self.root,
            env=self.env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            timeout=12,
        )
        self.assertNotEqual(refusal.returncode, 0)
        self.root = rollback
        self.env["HOME"] = str(rollback)
        self.binary = baseline
        self.start()
        self.assertFalse(
            self.status(old, "owner-slot")["structuredContent"]["is_logged_in"]
        )
        self.status(guests[1][2], "main", 401)


if __name__ == "__main__":
    unittest.main()
