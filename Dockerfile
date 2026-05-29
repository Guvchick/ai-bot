FROM golang:1.22-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/ai-bot ./cmd/bot

FROM alpine:3.20

RUN adduser -D -H -u 10001 app
USER app
COPY --from=build /out/ai-bot /usr/local/bin/ai-bot
ENTRYPOINT ["/usr/local/bin/ai-bot"]
