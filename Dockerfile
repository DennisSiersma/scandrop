# syntax=docker/dockerfile:1
# ScanDrop in een container: handig op een server (bijvoorbeeld naast
# Paperless-ngx) die altijd aan staat.
FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w" -o /scandrop .

FROM scratch
COPY --from=build /scandrop /scandrop
ENV SCANDROP_CONFIG_DIR=/config \
    SCANDROP_FOLDER=/scans \
    SCANDROP_NA_SCAN=niets \
    SCANDROP_MELDING=false \
    SCANDROP_BIJWERKEN=false
VOLUME ["/config", "/scans"]
ENTRYPOINT ["/scandrop"]
CMD ["start"]
