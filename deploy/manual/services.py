"""Two independent HTTP fixtures with the response shapes used by vmcp-tools."""
import json
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

DATA = {
    "customers": {
        "customer": ("id", {"A": {"account": "B"}, "C": {"account": "D"}}),
        "orders": ("account", {"B": 2, "D": 3}),
    },
    "billing": {
        "payments": ("account", {"B": 0, "D": 7}),
        "risk": ("account", {"B": "low", "D": "high"}),
    },
}


class Handler(BaseHTTPRequestHandler):
    def reply(self, status, value):
        body = json.dumps(value).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        url = urlsplit(self.path)
        if url.path == "/openapi.json":
            return self.reply(200, self.server.spec)
        if url.path == "/healthz":
            return self.reply(200, {"service": self.server.role})
        route = DATA[self.server.role].get(url.path.removeprefix("/"))
        if not route:
            return self.reply(404, {"error": "Unknown operation"})
        key, rows = route
        values = parse_qs(url.query, keep_blank_values=True).get(key, [])
        if len(values) != 1 or not values[0]:
            return self.reply(400, {"error": f"Supply one {key}"})
        if values[0] not in rows:
            return self.reply(404, {"error": f"Unknown {key}"})
        self.reply(200, rows[values[0]])


if __name__ == "__main__":
    role = sys.argv[1]
    with ThreadingHTTPServer(("0.0.0.0", 8000), Handler) as server:
        server.role = role
        server.spec = json.loads(Path(__file__).with_name(role + ".json").read_text())
        server.serve_forever()
