"""Translate Go JSON events while retaining the original file for diagnostics."""
import json
import re
import sys
import xml.etree.ElementTree as ET

suite = ET.Element("testsuite", name="vmcp-core")
for line in open(sys.argv[1], encoding="utf-8"):
    event = json.loads(line)
    action = event["Action"]
    if action not in ("pass", "fail", "skip") or "Test" not in event:
        continue
    case = ET.SubElement(suite, "testcase", classname=event["Package"],
                         name=event["Test"], time=str(event.get("Elapsed", 0)))
    if action == "fail":
        ET.SubElement(case, "failure", message="See results.jsonl")
    elif action == "skip":
        ET.SubElement(case, "skipped")
suite.set("tests", str(len(suite)))
suite.set("failures", str(len(suite.findall("testcase/failure"))))
suite.set("skipped", str(len(suite.findall("testcase/skipped"))))
print(re.sub(r"[\x00-\x08\x0b\x0c\x0e-\x1f]", "", ET.tostring(suite, encoding="unicode")))
