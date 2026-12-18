"""Binary transfer helper. Pass a transfer's structuredContent on stdin, never argv."""
import argparse
from contextlib import contextmanager
import hashlib
import http.client
import json
import os
from pathlib import Path
import sys
import tempfile
from urllib.parse import urlsplit

BLOCK = 1024 * 1024


def describe(path):
    digest = hashlib.sha256()
    size = 0
    with path.open("rb") as source:
        while block := source.read(BLOCK):
            digest.update(block)
            size += len(block)
    return dict(filename=path.name, file_size=size, sha256=digest.hexdigest())


@contextmanager
def request(host, ticket, block=None, offset=0):
    conn = http.client.HTTPSConnection(host, timeout=1800)
    try:
        headers = {"X-Transfer-Token": ticket["transfer_token"]}
        if block is not None:
            headers.update({"Upload-Offset": str(offset), "Content-Type": "application/octet-stream"})
        conn.request(ticket["method"], ticket["path"], body=block, headers=headers)
        response = conn.getresponse()
        if response.status != 200:
            raise ValueError(f"transfer failed with HTTP {response.status}")
        with response:
            yield response
    finally:
        conn.close()


def transfer(endpoint, op, path, ticket):
    url = urlsplit(endpoint)
    if (url.scheme != "https" or not url.hostname or url.username is not None
            or url.query or url.fragment or not url.path.endswith("/mcp")
            or ticket["path"] != url.path + "/transfer"
            or ticket["method"] != {"put": "PUT", "get": "GET"}[op]):
        raise ValueError("ticket does not match the requested HTTPS MCP endpoint and operation")
    if op == "put":
        if path.stat().st_size != ticket["file_size"]:
            raise ValueError("file length changed")
        offset = 0
        with path.open("rb") as source:
            while block := source.read(BLOCK):
                with request(url.netloc, ticket, block, offset) as response:
                    reply = json.loads(response.read(4096))
                offset += len(block)
                if reply["offset"] != offset or reply["complete"] != (offset == ticket["file_size"]):
                    raise ValueError("unexpected upload acknowledgement")
        if not offset or offset != ticket["file_size"]:
            raise ValueError("incomplete upload")
        return dict(staged=True, file_size=offset)
    if path.exists():
        raise FileExistsError("destination already exists")
    digest = hashlib.sha256()
    with tempfile.TemporaryDirectory(dir=path.parent) as tmp:
        stage = Path(tmp) / "download"
        with request(url.netloc, ticket) as response, stage.open("xb") as output:
            while block := response.read(BLOCK):
                output.write(block)
                digest.update(block)
            if output.tell() != ticket["file_size"]:
                raise ValueError("incomplete download")
        stage.chmod(0o600)
        os.link(stage, path)
    return dict(file_size=ticket["file_size"], sha256=digest.hexdigest())


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("operation", choices=["describe", "put", "get"])
    parser.add_argument("file", type=Path)
    parser.add_argument("--endpoint", help="trusted HTTPS URL ending in /mcp")
    args = parser.parse_args()
    if args.operation == "describe":
        result = describe(args.file)
    else:
        if not args.endpoint:
            parser.error("--endpoint required for transfers")
        result = transfer(args.endpoint, args.operation, args.file, json.load(sys.stdin))
    print(json.dumps(result))


if __name__ == "__main__":
    try:
        main()
    except (ValueError, TypeError, KeyError, OSError, http.client.HTTPException):
        sys.exit("Transfer failed. Check ticket, file, endpoint and expiration. No message was sent by this helper.")
