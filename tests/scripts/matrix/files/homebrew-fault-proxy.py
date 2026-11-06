"""Plain-HTTP proxy in front of ghcr.io that can be told to fail.

The matrix stack's kurra is built with the homebrewfault tag and reaches
ghcr.io through this proxy (KURRA_TEST_HOMEBREW_UPSTREAM), while each homebrew
registry's stored upstream stays https://ghcr.io. It forwards every request to
ghcr.io unchanged and its answer back unchanged (a 401's token realm and a
blob's redirect included, so kurra exchanges tokens with ghcr.io itself and
follows the redirect to the blob host directly), unless a fault rule matches.

Environment:
  UPSTREAM     base URL (default https://ghcr.io)
  PORT         plain HTTP port kurra connects to (default 8080)
  ADMIN_PORT   plain HTTP port for the rules and the log (default 9901)

Admin endpoints (ADMIN_PORT):
  POST /__fault     {"match": "<path regex>", "status": 503, "times": 2,
                     "retry_after": "1"} answers the next `times` matching
                     requests (every one, when times is absent or -1) with
                     status, and without asking ghcr.io; "status": 0 closes
                     the connection instead
  POST /__clear     drops every rule
  GET  /__requests  JSON list of {method, path, status, faulted}
  POST /__reset     clears the log
"""

import http.client
import json
import os
import re
import threading
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

UPSTREAM = urllib.parse.urlsplit(os.environ.get("UPSTREAM", "https://ghcr.io"))
PORT = int(os.environ.get("PORT", "8080"))
ADMIN_PORT = int(os.environ.get("ADMIN_PORT", "9901"))

LOG = []
RULES = []
LOCK = threading.Lock()
HOP = {"connection", "keep-alive", "proxy-connection", "transfer-encoding", "upgrade", "te", "trailer", "host"}


def take_rule(path):
    """The first rule matching path, with one of its uses spent."""
    with LOCK:
        for rule in RULES:
            if rule["re"].search(path) and rule["times"] != 0:
                if rule["times"] > 0:
                    rule["times"] -= 1
                return dict(rule)
    return None


class Proxy(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def record(self, status, faulted):
        with LOCK:
            LOG.append({
                "method": self.command,
                "path": urllib.parse.urlsplit(self.path).path,
                "status": status,
                "faulted": faulted,
            })

    def forward(self):
        rule = take_rule(urllib.parse.urlsplit(self.path).path)
        if rule is not None:
            self.record(rule["status"], True)
            if rule["status"] == 0:
                self.close_connection = True
                self.connection.close()
                return
            body = b'{"errors":[{"code":"UNAVAILABLE","message":"fault injected"}]}'
            self.send_response(rule["status"])
            if rule.get("retry_after"):
                self.send_header("Retry-After", rule["retry_after"])
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            if self.command != "HEAD":
                self.wfile.write(body)
            return

        headers = {k: v for k, v in self.headers.items() if k.lower() not in HOP}
        conn_type = http.client.HTTPSConnection if UPSTREAM.scheme == "https" else http.client.HTTPConnection
        conn = conn_type(UPSTREAM.hostname, UPSTREAM.port, timeout=120)
        try:
            conn.request(self.command, self.path, headers=headers)
            resp = conn.getresponse()
            data = resp.read()
        finally:
            conn.close()
        self.record(resp.status, False)
        self.send_response(resp.status)
        for k, v in resp.getheaders():
            if k.lower() not in HOP and k.lower() != "content-length":
                self.send_header(k, v)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(data)

    do_GET = do_HEAD = forward


class Admin(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, code, payload):
        data = json.dumps(payload).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.path == "/__requests":
            with LOCK:
                self.reply(200, list(LOG))
        else:
            self.reply(404, {"error": "not found"})

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length) if length else b"{}"
        if self.path == "/__fault":
            spec = json.loads(raw)
            rule = {
                "re": re.compile(spec["match"]),
                "status": int(spec.get("status", 503)),
                "times": int(spec.get("times", -1)),
                "retry_after": spec.get("retry_after", ""),
            }
            with LOCK:
                RULES.append(rule)
            self.reply(200, {"ok": True})
        elif self.path == "/__clear":
            with LOCK:
                RULES.clear()
            self.reply(200, {"ok": True})
        elif self.path == "/__reset":
            with LOCK:
                LOG.clear()
            self.reply(200, {"ok": True})
        else:
            self.reply(404, {"error": "not found"})


def main():
    threading.Thread(target=ThreadingHTTPServer(("0.0.0.0", ADMIN_PORT), Admin).serve_forever, daemon=True).start()
    ThreadingHTTPServer(("0.0.0.0", PORT), Proxy).serve_forever()


if __name__ == "__main__":
    main()
