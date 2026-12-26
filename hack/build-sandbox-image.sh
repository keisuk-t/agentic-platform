#!/usr/bin/env bash
# Builds the python3+execd sandbox image and loads it into the kind cluster.
# Loading avoids pulling from a registry on every sandbox creation.
set -euo pipefail
cd "$(dirname "$0")/.."

CLUSTER_NAME="agentic-platform"
IMAGE="${SANDBOX_IMAGE:-agent-sandbox-python:dev}"

docker build -t "$IMAGE" sandbox/
kind load docker-image "$IMAGE" --name "$CLUSTER_NAME"
echo "loaded $IMAGE into kind cluster '$CLUSTER_NAME'"
