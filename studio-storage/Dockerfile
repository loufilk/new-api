# Build from this directory: docker build -t studio-storage .
FROM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
ENV CGO_ENABLED=0 GOWORK=off GOFLAGS=-trimpath

ARG TARGETOS
ARG TARGETARCH
ENV GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64}

WORKDIR /src
COPY go.mod ./
COPY main.go ./
COPY internal ./internal
RUN go build -ldflags "-s -w" -o /out/studio-storage .
# The data directory must exist in the image with the service user's
# ownership, so a new named volume mounted over it is writable.
RUN mkdir -p /out/data

FROM scratch
COPY --from=build /out/studio-storage /studio-storage
COPY --from=build --chown=65532:65532 /out/data /data
USER 65532:65532
ENV STUDIO_STORAGE_DATA_DIR=/data STUDIO_STORAGE_ADDR=:8080
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD ["/studio-storage", "healthcheck"]
ENTRYPOINT ["/studio-storage"]
