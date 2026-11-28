FROM golang:1.27-alpine AS build
WORKDIR /app

COPY go.mod ./
COPY *.go ./
RUN go test ./... && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o /alert-diagnostics .

FROM alpine:3.24
# Changes daily ( build-image.yml ), so this layer isn't served stale
# from the build cache.
ARG APK_DAY
# git and ssh: the timeline CronJob pushes postmortem drafts ( timeline.go ).
RUN apk upgrade --no-cache && apk add --no-cache git openssh-client && adduser -D -u 10001 appuser
USER appuser
WORKDIR /app

COPY --from=build /alert-diagnostics /app/alert-diagnostics

EXPOSE 8080
CMD ["/app/alert-diagnostics"]
