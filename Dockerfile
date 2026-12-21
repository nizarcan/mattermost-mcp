# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.25 AS build
WORKDIR /src
ARG TARGETOS=linux
# No default: BuildKit supplies TARGETARCH per --platform (setting a default
# overrides the automatic platform arg and produces an amd64 binary for arm64).
ARG TARGETARCH
ARG VERSION=dev
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
    -o /out/mattermost-mcp ./cmd/mattermost-mcp

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/mattermost-mcp /usr/local/bin/mattermost-mcp
USER nonroot:nonroot
EXPOSE 8732
ENTRYPOINT ["/usr/local/bin/mattermost-mcp"]
CMD ["serve"]
