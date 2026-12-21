#!/usr/bin/env bash
set -euo pipefail 

namespace="${NAMESPACE:-leakscan}"
max_age_hours="${MAX_AGE_HOURS:-26}"

last="$(kubectl get cronjob scanner -n "$namespace" -o jsonpath='{.status.lastSuccessfulTime}')"

if [ -z "$last" ]; then
  echo "STALE: scanner never succeeded"
  exit 1
fi

last_s="$(date -d "$last" +%s)"
now_s="$(date +%s)"
age_hours=$(( (now_s - last_s) / 3600 ))

if [ "$age_hours" -ge "$max_age_hours" ]; then
  echo "STALE: last success $last ($age_hours h ago)"
  exit 1
fi

echo "OK: last success $last ($age_hours h ago)"