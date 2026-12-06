#!/usr/bin/env bash
# Verify the public registry view. Retry only missing signatures and transient transport errors.
set -euo pipefail
if (( $# != 2 )); then
  echo "Usage: $0 IMAGE@DIGEST CERTIFICATE_IDENTITY" >&2
  exit 2
fi
image=$1
identity=$2
attempts=${VMCP_SIGNATURE_VERIFY_ATTEMPTS:-18}
delay=${VMCP_SIGNATURE_VERIFY_DELAY_SECONDS:-5}
if [[ ! "$attempts" =~ ^[1-9][0-9]?$ || ! "$delay" =~ ^(0|[1-9][0-9]?)$ ]] || (( attempts > 30 || delay > 30 )); then
  echo "Invalid bounded signature verification retry configuration" >&2
  exit 2
fi
output=$(mktemp)
trap 'rm -f "$output"' EXIT
deadline=$((SECONDS + 900))
for (( attempt=1; attempt<=attempts; attempt++ )); do
  remaining=$((deadline - SECONDS))
  if (( remaining <= 0 )); then
    cat "$output" >&2
    exit 1
  fi
  timeout=$((remaining < 60 ? remaining : 60))
  if cosign verify --timeout "${timeout}s" --certificate-oidc-issuer https://token.actions.githubusercontent.com \
      --certificate-identity "$identity" "$image" > "$output" 2>&1; then
    cat "$output"
    exit 0
  else
    code=$?
  fi
  if (( attempt == attempts )); then
    cat "$output" >&2
    exit "$code"
  fi
  if (( code == 10 )) && grep -qi 'no signatures found' "$output"; then
    reason="signature not visible"
  elif grep -Eqi 'i/o timeout|connection reset by peer|TLS handshake timeout|context deadline exceeded|TOOMANYREQUESTS|unexpected status (code )?(429|502|503|504)([^0-9]|$)' "$output"; then
    reason="temporary service error"
  else
    cat "$output" >&2
    exit "$code"
  fi
  pause=$((delay + RANDOM % (delay / 5 + 1)))
  if (( SECONDS + pause >= deadline )); then
    cat "$output" >&2
    exit "$code"
  fi
  echo "$image: $reason ($attempt/$attempts), retrying in ${pause}s" >&2
  sleep "$pause"
  delay=$((delay < 30 ? delay * 2 : 60))
done
