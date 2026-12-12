#!/usr/bin/env python3
"""Fake clash subscription server for ClashDog smoke tests.

Serves:
  /sub    clash YAML + subscription-userinfo header
  /b64    base64-wrapped clash YAML + userinfo
  /links  newline-separated proxy links (ss/trojan/vmess)
  other   HTTP 500

Nodes point at 127.0.0.1:8765 (this server) so latency probes get real
TCP results; one node points at an unresolvable host to exercise failures.

Run:  python scripts/fake-sub.py   (listens on 127.0.0.1:8765)
"""
import base64
import json
from http.server import BaseHTTPRequestHandler, HTTPServer

YAML = """port: 7890
proxies:
  - name: HK 01
    type: ss
    server: 127.0.0.1
    port: 8765
    cipher: aes-256-gcm
    password: sekrit
    udp: true
  - name: HK TLS
    type: trojan
    server: 127.0.0.1
    port: 8765
  - name: TKY 02
    type: vmess
    server: tk.example.invalid
    port: 443
    uuid: xxxx
    tls: true
proxy-groups:
  - name: PROXY
    type: select
    proxies: [HK 01, HK TLS, TKY 02]
  - name: auto
    type: url-test
    proxies: [HK 01, TKY 02]
"""

LINKS = "\n".join([
    "ss://aes-256-gcm:pw@127.0.0.1:8765/#LINK%20SS",
    "trojan://pw@127.0.0.1:8765#LINK%20Trojan",
    "vmess://" + base64.b64encode(json.dumps(
        {"ps": "LINK VM", "add": "127.0.0.1", "port": "8765", "net": "ws"}
    ).encode()).decode(),
])

# 2026-12-31T00:00:00Z
USERINFO = "upload=1073741824; download=5368709120; total=107374182400; expire=1798675200"


class Handler(BaseHTTPRequestHandler):
    def _send(self, code, body, extra=None):
        self.send_response(code)
        for k, v in (extra or {}).items():
            self.send_header(k, v)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path == "/sub":
            self._send(200, YAML.encode(), {
                "subscription-userinfo": USERINFO,
                "Content-Type": "text/yaml; charset=utf-8",
            })
        elif self.path == "/b64":
            self._send(200, base64.b64encode(YAML.encode()), {
                "subscription-userinfo": USERINFO,
            })
        elif self.path == "/links":
            self._send(200, LINKS.encode())
        else:
            self._send(500, b"boom\n")

    def log_message(self, *args):
        pass


if __name__ == "__main__":
    print("fake subscription server on 127.0.0.1:8765")
    HTTPServer(("127.0.0.1", 8765), Handler).serve_forever()