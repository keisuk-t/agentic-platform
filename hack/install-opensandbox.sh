#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
REPO_ROOT="$(pwd)"

OSB_REPO="https://github.com/opensandbox-group/OpenSandbox.git"
OSB_TAG="${OSB_TAG:-release-1.3.1}"
OSB_DIR=".tools/opensandbox"
NAMESPACE="opensandbox-system"

if [ ! -d "$OSB_DIR" ]; then
  git clone --depth 1 --branch "$OSB_TAG" "$OSB_REPO" "$OSB_DIR"
fi

kubectl create namespace opensandbox --dry-run=client -o yaml | kubectl apply -f -

cd "$OSB_DIR/manifests/charts"
helm dependency build opensandbox
helm upgrade --install opensandbox opensandbox \
  --namespace "$NAMESPACE" \
  --create-namespace \
  -f "$REPO_ROOT/deploy/opensandbox-values.yaml" \
  --wait --timeout 10m

kubectl -n "$NAMESPACE" get pods
