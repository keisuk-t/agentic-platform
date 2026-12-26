#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

CLUSTER_NAME="agentic-platform"

if kind get clusters | grep -qx "$CLUSTER_NAME"; then
  echo "kind cluster '$CLUSTER_NAME' already exists"
else
  kind create cluster --config hack/kind-config.yaml
fi

kubectl cluster-info --context "kind-$CLUSTER_NAME"
kubectl create namespace opensandbox --dry-run=client -o yaml | kubectl apply -f -
echo "done"
