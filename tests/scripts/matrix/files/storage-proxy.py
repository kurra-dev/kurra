"""TLS reverse proxy in front of the matrix stack's object storage.

It plays the load balancer clients reach storage through when kurra itself
reaches storage at an internal address: presigned URLs are signed for this
proxy's host, and it forwards them to storage unchanged, Host header and path
included, as a correct ingress must. It logs every request it forwards, so a
check can prove a client fetched a presigned URL and sent no Authorization.

Environment:
  UPSTREAM     storage base URL, e.g. http://kurra-matrix-rustfs:9000
  TLS_CERT     certificate file for the public host
  TLS_KEY      key file
  PORT         TLS port to listen on (default 443)
  ADMIN_PORT   plain HTTP port for the log (default 9900)
  PLAIN_PORT   plain HTTP port that proxies too (default 80), for a public
               endpoint that is http
  REWRITE_HOST when set, sends the upstream's own host instead of the
               client's: a misconfigured proxy, which breaks every signature

Admin endpoints (ADMIN_PORT):
  GET /__requests  JSON list of {method, path, query, authorization, status}
  POST /__reset    clears the log
"""

import http.client
import json
import os
import ssl
import threading
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

UPSTREAM = urllib.parse.urlsplit(os.environ["UPSTREAM"])
PORT = int(os.environ.get("PORT", "443"))
ADMIN_PORT = int(os.environ.get("ADMIN_PORT", "9900"))
PLAIN_PORT = int(os.environ.get("PLAIN_PORT", "80"))
REWRITE_HOST = bool(os.environ.get("REWRITE_HOST"))

LOG = []
LOCK = threading.Lock()
HOP = {"connection", "keep-alive", "proxy-connection", "transfer-encoding", "upgrade", "te", "trailer"}


class Proxy(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def forward(self):
        parts = urllib.parse.urlsplit(self.path)
        length = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(length) if length else None
        headers = {k: v for k, v in self.headers.items() if k.lower() not in HOP}
        if REWRITE_HOST:
            headers["Host"] = UPSTREAM.netloc
        conn = http.client.HTTPConnection(UPSTREAM.hostname, UPSTREAM.port or 80, timeout=60)
        try:
            conn.request(self.command, self.path, body=body, headers=headers)
            resp = conn.getresponse()
            data = resp.read()
        finally:
            conn.close()
        with LOCK:
            LOG.append({
                "method": self.command,
                "path": parts.path,
                "query": parts.query,
                "authorization": "Authorization" in self.headers,
                "status": resp.status,
            })
        self.send_response(resp.status)
        for k, v in resp.getheaders():
            if k.lower() not in HOP and k.lower() != "content-length":
                self.send_header(k, v)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(data)

    do_GET = do_HEAD = do_PUT = do_POST = do_DELETE = forward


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
        if self.path == "/__reset":
            with LOCK:
                LOG.clear()
            self.reply(200, {"ok": True})
        else:
            self.reply(404, {"error": "not found"})


def main():
    threading.Thread(target=ThreadingHTTPServer(("0.0.0.0", ADMIN_PORT), Admin).serve_forever, daemon=True).start()
    threading.Thread(target=ThreadingHTTPServer(("0.0.0.0", PLAIN_PORT), Proxy).serve_forever, daemon=True).start()
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.load_cert_chain(os.environ["TLS_CERT"], os.environ["TLS_KEY"])
    server = ThreadingHTTPServer(("0.0.0.0", PORT), Proxy)
    server.socket = ctx.wrap_socket(server.socket, server_side=True)
    server.serve_forever()


if __name__ == "__main__":
    main()
