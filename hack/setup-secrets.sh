#!/usr/bin/env bash
# Creates/updates the agent-codex-auth Secret from ~/.codex/auth.json.
# The access token expires (~1h); re-run this script to refresh it.
set -euo pipefail

AUTH_FILE="${CODEX_AUTH_JSON:-$HOME/.codex/auth.json}"
if [ ! -f "$AUTH_FILE" ]; then
  echo "not found: $AUTH_FILE" >&2
  exit 1
fi

kubectl create secret generic agent-codex-auth \
  --namespace default \
  --from-file=auth.json="$AUTH_FILE" \
  --dry-run=client -o yaml | kubectl apply -f -

echo "secret/agent-codex-auth updated from $AUTH_FILE"
echo "restart the agent to pick up the new token: kubectl rollout restart deploy/agent"
