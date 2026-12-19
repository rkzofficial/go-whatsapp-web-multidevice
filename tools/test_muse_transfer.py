import hashlib
import io
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import muse_transfer as helper


class TransferTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.path = Path(tmp.name) / "file.pdf"
        self.endpoint = "https://example.org/api/mcp"
        self.data = b"document" * 700000
        self.ticket = dict(method="PUT", transfer_token="fixture", path="/api/mcp/transfer",
                           file_size=len(self.data))

    @patch("muse_transfer.http.client.HTTPSConnection")
    def test_round_trip(self, https):
        self.path.write_bytes(self.data)
        digest = hashlib.sha256(self.data).hexdigest()
        self.assertEqual(helper.describe(self.path)["sha256"], digest)
        received = bytearray()

        def respond():
            args = https.return_value.request.call_args
            method, path = args.args
            self.assertEqual(path, self.ticket["path"])
            headers = args.kwargs["headers"]
            self.assertEqual(headers["X-Transfer-Token"], "fixture")
            if method == "PUT":
                self.assertEqual(int(headers["Upload-Offset"]), len(received))
                received.extend(args.kwargs["body"])
                body = json.dumps(dict(offset=len(received), complete=received == self.data)).encode()
            else:
                body = received
            response = io.BytesIO(body)
            response.status = 200
            return response

        https.return_value.getresponse.side_effect = respond
        self.assertTrue(helper.transfer(self.endpoint, "put", self.path, self.ticket)["staged"])
        self.assertEqual(received, self.data)
        self.ticket["method"] = "GET"
        with self.assertRaises(FileExistsError):
            helper.transfer(self.endpoint, "get", self.path, self.ticket)
        self.path.unlink()
        result = helper.transfer(self.endpoint, "get", self.path, self.ticket)
        self.assertEqual(result["sha256"], digest)
        self.assertEqual(self.path.read_bytes(), self.data)
        self.path.unlink()
        received.pop()
        with self.assertRaises(ValueError):
            helper.transfer(self.endpoint, "get", self.path, self.ticket)
        self.assertFalse(self.path.exists())

    @patch("muse_transfer.http.client.HTTPSConnection")
    def test_reject_untrusted_path(self, https):
        self.ticket["path"] = "https://elsewhere.invalid/"
        with self.assertRaises(ValueError):
            helper.transfer(self.endpoint, "put", self.path, self.ticket)
        https.assert_not_called()

    @patch.dict("os.environ", {"HTTPS_PROXY": "http://user:p%40ss@proxy.example:8888"}, clear=True)
    @patch("muse_transfer.http.client.HTTPSConnection")
    def test_authenticated_proxy_and_reuse(self, https):
        self.path.write_bytes(self.data)
        def ack():
            req = https.return_value.request.call_args
            headers = req.kwargs["headers"]
            self.assertNotIn("Proxy-Authorization", headers)
            end = int(headers["Upload-Offset"]) + len(req.kwargs["body"])
            response = io.BytesIO(json.dumps(dict(offset=end, complete=end == len(self.data))).encode())
            response.status = 200
            return response
        https.return_value.getresponse.side_effect = ack
        helper.transfer(self.endpoint, "put", self.path, self.ticket, block_size=2 * helper.BLOCK)
        https.assert_called_once_with("proxy.example", 8888, timeout=40)
        https.return_value.set_tunnel.assert_called_once_with(
            "example.org", 443, headers={"Proxy-Authorization": "Basic dXNlcjpwQHNz"})
        self.assertEqual(https.return_value.request.call_count, 3)
        https.return_value.close.assert_called_once()

    @patch.dict("os.environ", {"https_proxy": "http://proxy", "no_proxy": "example.org"}, clear=True)
    @patch("muse_transfer.http.client.HTTPSConnection")
    def test_no_proxy_and_rejection(self, https):
        self.path.write_bytes(self.data)
        response = io.BytesIO()
        response.status = 413
        https.return_value.getresponse.return_value = response
        with self.assertRaises(helper.BlockTooLarge):
            helper.transfer(self.endpoint, "put", self.path, self.ticket)
        https.assert_called_once_with("example.org", timeout=40)
        https.return_value.set_tunnel.assert_not_called()
        https.return_value.request.assert_called_once()

    @patch("muse_transfer.http.client.HTTPSConnection")
    def test_resume(self, https):
        self.path.write_bytes(self.data)
        ticket = dict(self.ticket, sha256=helper.describe(self.path)["sha256"])
        conn = https.return_value
        def respond():
            req = conn.request.call_args
            if req.args[0] == "HEAD":
                reply = io.BytesIO()
                reply.status = 204
                reply.getheader = {"Upload-Offset": "400", "Upload-Complete": "false"}.get
            else:
                self.assertEqual(req.kwargs["headers"]["Upload-Offset"], "400")
                self.assertEqual(req.kwargs["body"], self.data[400:])
                reply = io.BytesIO(json.dumps(dict(offset=len(self.data), complete=True)).encode())
                reply.status = 200
            return reply
        conn.getresponse.side_effect = respond
        result = helper.transfer(self.endpoint, "put", self.path, ticket, resume=True)
        self.assertTrue(result["staged"])
        self.assertEqual(result["starting_offset"], 400)
        self.assertEqual(conn.request.call_count, 2)
        self.path.write_bytes(b"x" * len(self.data))
        with self.assertRaises(ValueError):
            helper.transfer(self.endpoint, "put", self.path, ticket, resume=True)
        self.assertEqual(conn.request.call_count, 2)
