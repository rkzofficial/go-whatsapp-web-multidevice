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
