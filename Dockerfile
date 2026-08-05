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
# includes the browser client, which buildWasm.sh must have built first
COPY http_content /http_content

WORKDIR /
ENTRYPOINT [ "/appetizer" ]
