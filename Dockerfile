FROM golang:alpine AS builder

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o ko-epggrab .

# ----

FROM alpine:3.21

RUN apk --no-cache add ca-certificates

ENV TZ=Asia/Seoul
ENV HTTP_ADDR=:8080

# 최초 config.yaml 생성 시 seed 값 (이후에는 웹 UI 또는 config.yaml에서 변경)
ENV CRON_CHANNEL_FETCH="0 0 * * 1"
ENV CRON_GENERATE_XMLTV="0 */12 * * *"

# 설정 / 채널 캐시
ENV CONFIG_PATH=/conf/config.yaml
ENV CHANNELS_CACHE_PATH=/conf/channels.json

# tvheadend의 /config/epggrab 과 같은 volume을 /epggrab 에 마운트해 xmltv.sock 공유
ENV XMLTV_PATH=/epggrab/xmltv.xml
ENV XMLTV_SOCK_PATH=/epggrab/xmltv.sock

RUN mkdir -p /conf /epggrab

WORKDIR /app
COPY --from=builder /app/ko-epggrab .

EXPOSE 8080
ENTRYPOINT ["./ko-epggrab"]
