"""Summarize successful independent cgroup runs. Pass the run output directory."""
import re
import statistics
import sys
from pathlib import Path

root = Path(sys.argv[1])
groups = {}
for path in sorted(root.glob("[0-9]*-*")):
    if path.name.endswith("-worker"):
        continue
    text = path.read_text()
    if not text.rstrip().endswith("PASS"):
        raise SystemExit(f"incomplete run: {path}")
    row = dict(re.findall(r"(\w+)=(\S+)", text.split("RESULT ")[1]))
    if row["sql"] != row["n"]:
        raise SystemExit(f"SQL regression: {path}")
    end = text.split("resources end ")[1]
    peak = int(re.search(r"peak=(\d+)", end)[1]) / 2**20
    metrics = [int(row[k]) / 1000 for k in ("p50us", "p95us", "p99us", "service99us")]
    groups.setdefault(path.name.split("-", 1)[1], []).append([*metrics, peak])
print("mode runs scheduled_ms(p50 p95 p99) service_p99_ms gateway_peak_MiB")
for mode, rows in sorted(groups.items()):
    print(mode, len(rows), *(round(statistics.median(col), 3) for col in zip(*rows)))
