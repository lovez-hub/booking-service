FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .

FROM build AS tests
CMD ["go", "test", "-count=1", "-tags=integration", "-coverpkg=./...", "./..."]

FROM build AS binary
ARG SERVICE=api
RUN case "$SERVICE" in \
      api|outbox-relay) service_dir=booking ;; \
      analytics|notifications|conference-mock|web) service_dir="$SERVICE" ;; \
      *) echo "Unknown service: $SERVICE" >&2; exit 1 ;; \
    esac && \
    CGO_ENABLED=0 go build -trimpath -o /out/server "./services/$service_dir/cmd/$SERVICE"

FROM alpine:3.25 AS runtime
RUN apk add --no-cache curl
COPY --from=binary /out/server /usr/local/bin/room-booking
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["room-booking"]
