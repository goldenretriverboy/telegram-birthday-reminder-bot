FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations
COPY prompts ./prompts
RUN mkdir -p /data && CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w" -o /bot ./cmd/bot

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build --chown=65532:65532 /data /data
COPY --from=build /bot /bot
USER 65532:65532
ENV DB_PATH=/data/bot.db
ENTRYPOINT ["/bot"]
