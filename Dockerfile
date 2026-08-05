# The browser client is architecture independent, so it is built once on the
# native build platform instead of once per --platform under emulation.
FROM --platform=${BUILDPLATFORM} golang:1.25 AS wasm

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN ./buildWasm.sh

# The binary is compiled here rather than on the host so that buildx cross
# compiles it correctly for each --platform it is asked for. TARGETOS and
# TARGETARCH are supplied by buildx.
FROM golang:1.25 AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o /out/appetizer ./main.go

FROM debian:bookworm-slim

RUN apt update && apt install ca-certificates -y && rm -rf /var/lib/apt/lists/*

COPY --from=build /out/appetizer /
COPY http_content /http_content
# the browser client, built in the wasm stage above
COPY --from=wasm /src/http_content/wasm /http_content/wasm

WORKDIR /
ENTRYPOINT [ "/appetizer" ]
