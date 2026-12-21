#!/usr/bin/env bash
set -euo pipefail

namespace="${NAMESPACE:-leakscan}"
msg="$1"
hook="$(kubectl get secret discord -n "$namespace" -o jsonpath='{.data.webhook}' | base64 -d)"
body="$(printf '{"content": "%s"}' "$msg")"
printf 'url = "%s"\n' "$hook" | curl -sS --fail --max-time 10 -K - -H 'Content-Type: application/json' --data "$body"
echo "discord: sent"