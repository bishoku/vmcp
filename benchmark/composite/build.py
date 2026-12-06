"""Build 100 distinct checked TinyGo reactors for the isolated capacity test."""
import argparse
import base64
import concurrent.futures
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import tempfile

SOURCE = '''package main

import "github.com/bishoku/vmcp-tools/sdk"

func main() {}
type Input struct { ID string `json:"id"` }
type Account struct { Account string `json:"account"` }
func lookup(c sdk.Context, input Input) (Account, error) {
    var a,b Account
    input.ID = "PLUGIN/" + input.ID
    err := c.Parallel(sdk.Request{Name:"first",Args:input,Into:&a}, sdk.Request{Name:"second",Args:input,Into:&b})
    if err != nil || a.Account != b.Account { return Account{}, err }
    return a,nil
}

//go:wasmexport vmcp_reset
func reset() uint32 { return sdk.Reset() }
'''


def build(index, output):
    name = f"load{index:03d}"
    with tempfile.TemporaryDirectory() as tmp:
        project = Path(tmp, "guest")
        fixture = Path(__file__).resolve().parents[2] / "tests/composite/customer"
        project.mkdir()
        for file in ("go.mod", "go.sum"):
            shutil.copyfile(fixture / file, project / file)
        template = json.loads((fixture / "plugin.json").read_text())["tools"]
        account = next(tool for tool in template if tool["name"] == "account")
        source = SOURCE.replace("PLUGIN", name)
        tools = []
        for n in range(5):
            tool = f"lookup{n}"
            tools.append(dict(account, name=tool, dependencies=["first", "second"]))
            source += f"\n//go:wasmexport vmcp_tool_{tool}\nfunc {tool}() {{ sdk.Run(lookup) }}\n"
        (project / "main.go").write_text(source)
        (project / "plugin.json").write_text(json.dumps(dict(abi="c1", name=name, version="1.0.0", tools=tools)))
        for cmd in (["go", "mod", "tidy"], ["vmcp-tools", "composite-rest", "build"], ["vmcp-tools", "composite-rest", "validate", "plugin.vmcp"]):
            subprocess.run(cmd, cwd=project, check=True)
        path = output / (name + ".vmcp")
        shutil.copyfile(project / "plugin.vmcp", path)
        return hashlib.sha256(base64.b64decode(json.loads(path.read_text())["wasm"])).hexdigest()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path)
    parser.add_argument("--jobs", type=int, default=3)
    args = parser.parse_args()
    args.output.mkdir()
    with concurrent.futures.ThreadPoolExecutor(args.jobs) as workers:
        hashes = set(workers.map(lambda i: build(i, args.output), range(100)))
    if len(hashes) != 100:
        raise SystemExit("Expected 100 distinct WASM digests")
    print("Built 100 distinct WASM reactors, five tools each")
