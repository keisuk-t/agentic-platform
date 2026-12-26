#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

CLUSTER_NAME="agentic-platform"
IMAGE="agent:dev"

docker build -t "$IMAGE" agent/
kind load docker-image "$IMAGE" --name "$CLUSTER_NAME"
kubectl apply -f deploy/agent-pool.yaml -f deploy/agent-config.yaml -f deploy/agent-deployment.yaml
kubectl rollout restart deploy/agent
kubectl rollout status deploy/agent --timeout 120s
