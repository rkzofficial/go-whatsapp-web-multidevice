"""Binary transfer helper. Pass a transfer's structuredContent on stdin, never argv."""
import argparse
import base64
from contextlib import contextmanager
import hashlib
import http.client
import json
import os
from pathlib import Path
import sys
import tempfile
from urllib.parse import unquote, urlsplit
from urllib.request import getproxies_environment, proxy_bypass_environment

BLOCK = 1024 * 1024
UPLOAD_BLOCK = 8 * BLOCK


def describe(path):
    digest = hashlib.sha256()
    size = 0
    with path.open("rb") as source:
        while block := source.read(BLOCK):
            digest.update(block)
            size += len(block)
    return dict(filename=path.name, file_size=size, sha256=digest.hexdigest())


def connection(host, timeout):
    proxies = getproxies_environment()
    proxy = proxies.get("https")
    if not proxy or proxy_bypass_environment(host, proxies):
        return http.client.HTTPSConnection(host, timeout=timeout)
    # TLS is established to the MCP origin after the proxy accepts CONNECT.
    # Proxy credentials must never become part of the inner request.
    addr = urlsplit(proxy if "://" in proxy else "http://" + proxy)
    if (addr.scheme != "http" or not addr.hostname or addr.path not in ("", "/")
            or addr.query or addr.fragment):
        raise ValueError("Expected an HTTP CONNECT proxy")
    target = urlsplit("https://" + host)
    headers = {}
    if addr.username is not None:
        credentials = unquote(addr.username) + ":" + unquote(addr.password or "")
        headers["Proxy-Authorization"] = "Basic " + base64.b64encode(credentials.encode()).decode()
    conn = http.client.HTTPSConnection(addr.hostname, addr.port or 80, timeout=timeout)
    conn.set_tunnel(target.hostname, target.port or 443, headers=headers)
    return conn


@contextmanager
def request(conn, ticket, block=None, offset=0):
    headers = {"X-Transfer-Token": ticket["transfer_token"]}
    if block is not None:
        headers.update({"Upload-Offset": str(offset), "Content-Type": "application/octet-stream"})
    conn.request(ticket["method"], ticket["path"], body=block, headers=headers)
    response = conn.getresponse()
    with response:
        if response.status == 413:
            raise BlockTooLarge()
        if response.status != 200:
            raise ValueError(f"transfer failed with HTTP {response.status}")
        yield response


class BlockTooLarge(ValueError):
    pass


def upload_offset(conn, ticket):
    conn.request("HEAD", ticket["path"], headers={"X-Transfer-Token": ticket["transfer_token"]})
    with conn.getresponse() as response:
        if response.status != 204:
            raise ValueError("upload status unavailable")
        offset = int(response.getheader("Upload-Offset", "-1"))
        complete = response.getheader("Upload-Complete")
        if not 0 <= offset <= ticket["file_size"] or complete != str(offset == ticket["file_size"]).lower():
            raise ValueError("invalid upload status")
        response.read()
        return offset


def transfer(endpoint, op, path, ticket, *, block_size=UPLOAD_BLOCK, timeout=40, resume=False):
    url = urlsplit(endpoint)
    if (url.scheme != "https" or not url.hostname or url.username is not None
            or url.query or url.fragment or not url.path.endswith("/mcp")
            or ticket["path"] != url.path + "/transfer"
            or ticket["method"] != {"put": "PUT", "get": "GET"}[op]):
        raise ValueError("ticket does not match the requested HTTPS MCP endpoint and operation")
    if resume and (op != "put" or not ticket.get("sha256") or describe(path)["sha256"] != ticket["sha256"]):
        raise ValueError("resume needs the original upload file and ticket")
    block_size = min(block_size, ticket.get("max_block_bytes", block_size))
    if block_size <= 0 or timeout <= 0:
        raise ValueError("Expected positive block size and timeout")
    conn = connection(url.netloc, timeout)
    try:
        offset = upload_offset(conn, ticket) if resume else 0
        result = stream(conn, op, path, ticket, block_size, offset)
        if resume:
            result["starting_offset"] = offset
        return result
    finally:
        conn.close()


def stream(conn, op, path, ticket, block_size, offset):
    if op == "put":
        if path.stat().st_size != ticket["file_size"]:
            raise ValueError("file length changed")
        with path.open("rb") as source:
            source.seek(offset)
            while block := source.read(block_size):
                with request(conn, ticket, block, offset) as response:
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
        with request(conn, ticket) as response, stage.open("xb") as output:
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
    parser.add_argument("--block-mib", type=int, default=8, help="upload block size in MiB (default 8)")
    parser.add_argument("--timeout", type=int, default=40, help="socket timeout in seconds")
    parser.add_argument("--resume", action="store_true", help="check the staged offset before continuing PUT")
    args = parser.parse_args()
    if args.resume and args.operation != "put":
        parser.error("--resume is for put only")
    if args.operation == "describe":
        result = describe(args.file)
    else:
        if not args.endpoint:
            parser.error("--endpoint required for transfers")
        result = transfer(args.endpoint, args.operation, args.file, json.load(sys.stdin),
                          block_size=args.block_mib * BLOCK, timeout=args.timeout, resume=args.resume)
    print(json.dumps(result))


if __name__ == "__main__":
    try:
        main()
    except BlockTooLarge:
        sys.exit("HTTP 413. Retry the same ticket with --resume and a smaller --block-mib.")
    except (ValueError, TypeError, KeyError, OSError, http.client.HTTPException):
        sys.exit("Transfer failed. Check ticket, file, endpoint and expiration. No message was sent by this helper.")
