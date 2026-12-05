"""Check the local lab without creating any vMCP configuration."""
import json
from pathlib import Path
from urllib.request import Request, urlopen

ROOT = Path(__file__).resolve().parent
WEB = "http://127.0.0.1:15173"
MCP = "http://127.0.0.1:19100/mcp"


def request(url, payload=None, headers=None, method=None):
    data = None if payload is None else json.dumps(payload).encode()
    req = Request(url, data, {"Content-Type": "application/json", **(headers or {})}, method=method)
    with urlopen(req, timeout=5) as response:
        return response.headers, response.read()


def get(url):
    return json.loads(request(url)[1])


def check_mcp():
    headers = {"Accept": "application/json, text/event-stream"}

    def rpc(name, params, seq):
        return request(MCP, {"jsonrpc": "2.0", "id": seq, "method": name, "params": params}, headers)

    response, _ = rpc("initialize", {
        "protocolVersion": "2025-06-18", "capabilities": {},
        "clientInfo": {"name": "manual-check", "version": "1"},
    }, 1)
    headers["Mcp-Session-Id"] = response["Mcp-Session-Id"]
    headers["MCP-Protocol-Version"] = "2025-06-18"
    try:
        request(MCP, {"jsonrpc": "2.0", "method": "notifications/initialized"}, headers)
        tools = json.loads(rpc("tools/list", {}, 2)[1])["result"]["tools"]
        assert {"echo", "add", "fail"} <= {t["name"] for t in tools}
        result = json.loads(rpc("tools/call", {"name": "echo", "arguments": {"message": "hello"}}, 3)[1])
        assert result["result"]["content"][0]["text"] == "hello"
    finally:
        request(MCP, headers=headers, method="DELETE")


def main():
    assert b'<div id="root"' in request(WEB)[1]
    request("http://127.0.0.1:18081/readyz")
    ready = get("http://127.0.0.1:18080/readyz")
    assert ready["ready"] and ready["composite"]["configured"]
    env = dict(line.split("=", 1) for line in (ROOT / ".env").read_text().splitlines())
    auth = {"Authorization": "Bearer " + env["LAB_ADMIN_TOKEN"], "X-VMCP-CSRF": "1"}
    request(WEB + "/api/v1/me", headers=auth)
    print("Web, control plane and embedded gateway ready")
    check_mcp()
    print("MCP discovery and echo passed")
    for role, port, names in [("customers", 19101, {"customer", "orders"}),
                              ("billing", 19102, {"payments", "risk"})]:
        spec = get(f"http://127.0.0.1:{port}/openapi.json")
        assert spec == json.loads((ROOT / (role + ".json")).read_text())
        body = request(WEB + "/api/v1/rest-imports", {"document": json.dumps(spec)}, auth)[1]
        ops = json.loads(body)["operations"]
        assert {op["operation"]["name"] for op in ops if not op["errors"]} == names
    for customer, account, orders, overdue, risk in [("A", "B", 2, 0, "low"), ("C", "D", 3, 7, "high")]:
        assert get(f"http://127.0.0.1:19101/customer?id={customer}") == {"account": account}
        assert get(f"http://127.0.0.1:19101/orders?account={account}") == orders
        assert get(f"http://127.0.0.1:19102/payments?account={account}") == overdue
        assert get(f"http://127.0.0.1:19102/risk?account={account}") == risk
    print("Both OpenAPI previews and REST scenarios passed")


if __name__ == "__main__":
    main()
