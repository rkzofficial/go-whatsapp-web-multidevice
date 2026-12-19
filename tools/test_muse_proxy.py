"""Loopback TLS test with an authenticated CONNECT relay and synthetic bytes."""
import http.server
import json
import os
from pathlib import Path
import selectors
import shutil
import socket
import socketserver
import ssl
import subprocess
import tempfile
import threading
import unittest
from unittest.mock import patch

import muse_transfer as helper


class Origin(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def do_PUT(self):
        data = self.server.data
        assert int(self.headers["Upload-Offset"]) == len(data)
        data.extend(self.rfile.read(int(self.headers['Content-Length'])))
        self.reply(json.dumps(dict(offset=len(data), complete=len(data) == self.server.size)).encode())

    def do_GET(self):
        self.reply(self.server.data)

    def reply(self, body):
        assert "Proxy-Authorization" not in self.headers
        assert self.headers["X-Transfer-Token"] == "fixture"
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


class Proxy(socketserver.StreamRequestHandler):
    def handle(self):
        assert self.rfile.readline().startswith(b"CONNECT localhost:")
        hdr = http.client.parse_headers(self.rfile)
        assert hdr.get("Proxy-Authorization") == "Basic dXNlcjpwQHNz"
        assert "X-Transfer-Token" not in hdr
        self.server.connections += 1
        with socket.create_connection(self.server.origin) as dest, selectors.DefaultSelector() as sel:
            self.wfile.write(b"HTTP/1.1 200 OK\r\n\r\n")
            sel.register(self.connection, 1, dest)
            sel.register(dest, 1, self.connection)
            while True:
                ready = sel.select(10)
                if not ready:
                    return
                for key, _ in ready:
                    block = key.fileobj.recv(65536)
                    if not block:
                        return
                    key.data.sendall(block)


@unittest.skipUnless(shutil.which("openssl"), "openssl unavailable")
class RelayTest(unittest.TestCase):
    def test_roundtrip(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        folder = Path(tmp.name)
        (folder / "config").write_text("[req]\ndistinguished_name=dn\nx509_extensions=ext\n[dn]\n[ext]\nsubjectAltName=DNS:localhost\n")
        subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-keyout", "key",
                        "-out", "cert", "-nodes", "-days", "1", "-subj", "/CN=localhost",
                        "-config", "config"], cwd=folder, check=True, capture_output=True)
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        ctx.load_cert_chain(folder / "cert", folder / "key")
        origin = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Origin)
        origin.socket = ctx.wrap_socket(origin.socket, server_side=True)
        proxy = socketserver.ThreadingTCPServer(("127.0.0.1", 0), Proxy)
        proxy.origin = origin.server_address
        proxy.connections = 0
        origin.data = bytearray()
        origin.size = 9 * helper.BLOCK + 1
        for srv in [proxy, origin]:
            threading.Thread(target=srv.serve_forever, daemon=True).start()
            self.addCleanup(srv.server_close)
            self.addCleanup(srv.shutdown)
        p = folder / "synthetic"
        p.write_bytes(os.urandom(origin.size))
        endpoint = "https://localhost:%s/mcp" % origin.server_address[1]
        ticket = dict(method="PUT", transfer_token="fixture", path="/mcp/transfer", file_size=origin.size)
        trust = ssl.create_default_context(cafile=str(folder / "cert"))
        with patch("ssl._create_default_https_context", return_value=trust), patch.dict(os.environ, {"HTTPS_PROXY": "http://user:p%40ss@127.0.0.1:" + str(proxy.server_address[1]),
                                    "SSL_CERT_FILE": str(folder / "cert")}, clear=True):
            self.assertTrue(helper.transfer(endpoint, "put", p, ticket, timeout=5)["staged"])
            ticket["method"] = "GET"
            result = helper.transfer(endpoint, "get", folder / "out", ticket, timeout=5)
            self.assertEqual(result["sha256"], helper.describe(p)["sha256"])
            self.assertEqual(proxy.connections, 2)
