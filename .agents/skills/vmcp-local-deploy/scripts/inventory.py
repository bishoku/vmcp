"""Fingerprint local configuration without emitting credentials or resource names."""

import hashlib
import json
from pathlib import Path
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def main():
    env = Path(__file__).resolve().parents[4] / "deploy/manual/.env"
    token = next(
        (line.partition("=")[2] for line in env.read_text().splitlines()
         if line.startswith("LAB_ADMIN_TOKEN=")), ""
    )
    if not token:
        raise SystemExit("Missing local admin token")
    client = build_opener(ProxyHandler({}), NoRedirect())
    for kind in ("upstreams", "virtual-servers", "agent-keys", "identity-bindings"):
        request = Request(
            f"http://127.0.0.1:15173/api/v1/{kind}",
            headers={"Authorization": f"Bearer {token}"},
        )
        with client.open(request, timeout=10) as response:
            items = json.load(response)["items"] or []
        rows = sorted((item["slug"], item.get("version")) for item in items)
        digest = hashlib.sha256(json.dumps(rows).encode()).hexdigest()
        print(kind, len(rows), digest)


if __name__ == "__main__":
    main()
