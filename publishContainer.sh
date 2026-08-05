#!/usr/bin/env bash
set -eo pipefail

# both the go binary and the browser client are compiled inside the image build -
# see the Dockerfile. Nothing here needs a go toolchain on the host. buildWasm.sh is
# still what you run for local `go run` development.

echo "<html><body>$(git rev-parse --short HEAD)</body></html>" > http_content/version.html


if [ "local" == "${1}" ]; then
  echo "LOADING LOCALLY instead of pushing to dockerhub"
  _BUILDX_PLATFORM=""
  _BUILDX_ACTION="--load"
  _TAG="local"
else
  _BUILDX_PLATFORM="--platform linux/amd64,linux/arm64"
  _BUILDX_ACTION="--push"
  # the caller (a human, or the publish workflow) can pick the tag, default to latest
  _TAG="${1:-latest}"
fi

# override to publish somewhere other than the official repo, e.g. a fork testing the workflow
_IMAGE="${APPETIZER_IMAGE:-openziti/appetizer}"

docker buildx create \
  --use --name=ziti-ziti-appetizer-builder --driver docker-container 2>/dev/null \
  || docker buildx use --default ziti-ziti-appetizer-builder
  
  
eval docker buildx build "${_BUILDX_PLATFORM}" "." \
  --tag "${_IMAGE}:${_TAG}" \
  "${_BUILDX_ACTION}"

git checkout http_content/version.html
