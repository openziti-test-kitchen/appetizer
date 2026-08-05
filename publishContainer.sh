#!/usr/bin/env bash
set -eo pipefail

# the go binary is compiled inside the image build so that buildx cross compiles it
# for each target platform - see the Dockerfile. The browser client is not, because
# it is architecture independent and is served as a static file, so it has to exist
# before the image is built.
./buildWasm.sh

echo "<html><body>$(git rev-parse --short HEAD)</body></html>" > http_content/version.html


if [ "local" == "${1}" ]; then
  echo "LOADING LOCALLY instead of pushing to dockerhub"
  _BUILDX_PLATFORM=""
  _BUILDX_ACTION="--load"
  _TAG="local"
else
  _BUILDX_PLATFORM="--platform linux/amd64,linux/arm64"
  _BUILDX_ACTION="--push"
  _TAG="latest"
fi

docker buildx create \
  --use --name=ziti-ziti-appetizer-builder --driver docker-container 2>/dev/null \
  || docker buildx use --default ziti-ziti-appetizer-builder
  
  
eval docker buildx build "${_BUILDX_PLATFORM}" "." \
  --tag "openziti/appetizer:${_TAG}" \
  "${_BUILDX_ACTION}"

git checkout http_content/version.html
