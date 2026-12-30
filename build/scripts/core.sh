#!/usr/bin/env bash
set -euo pipefail
python3 ../scripts/check-exporter-isolation.py
deps=$(go list -deps ./cmd/...)
if grep -Fxq github.com/bishoku/vmcp/core/migrations <<<"$deps"; then
  echo "Production binaries import legacy migrations" >&2
  exit 1
fi
go vet ./...
if [[ ${VMCP_REQUIRE_INTEGRATION:-0} == 1 ]]; then
  go test -tags sqlbudget -count=1 -run '^TestSQLBudget$' -v ./internal/controlplane | tee /reports/sqlbudget.log
  grep -q '^--- PASS: TestSQLBudget ' /reports/sqlbudget.log
  flags=(-race)
else
  echo "Quick tests only. Integration skips are expected."
  flags=(-short)
fi
trap 'if [[ -s /reports/results.jsonl ]]; then python3 ../build/scripts/junit.py /reports/results.jsonl > /reports/junit.xml; fi' EXIT
# Exact names keep local unit tests for the same adapters in scope.
excluded=(
  TestRedisSharedBetweenNodes TestSharedTargetQuota
  TestBrokerPublishDuplicateAndCancellation TestBrokerConfirmReturnReconnectAndCancellation
  TestRealWireMockScopedDynamicRESTExecution TestVisualEditorMatchersAgainstWireMock
  TestMockUpstreamThroughVirtualMCP
  TestManagementMCPSDK TestPinnedTypeScriptSDKInterop TestPinnedRevisionMatrix
  TestEmbeddedSDKReuse TestPluginCLIArtifact TestEmbeddedComposite TestEmbeddedCompositeSystemRoots
  TestOperationalLoad
)
pattern=$(IFS='|'; echo "${excluded[*]}")
echo "Excluded from on-prem checks: ${excluded[*]}"
go test "${flags[@]}" -count=1 -skip "^($pattern)$" -json ./... | tee /reports/results.jsonl |
  python3 -u -c 'import json,sys
for line in sys.stdin:
    e=json.loads(line)
    if e["Action"]=="fail" or ("Test" not in e and e["Action"]=="pass"):
        print(e["Action"],e["Package"],e.get("Test",""))'
if [[ ${VMCP_REQUIRE_INTEGRATION:-0} == 1 ]]; then
  python3 ../scripts/check-test-results.py /reports/results.jsonl
fi
