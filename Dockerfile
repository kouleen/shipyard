FROM golang:1.26-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o shipyard .

# 运行阶段：需要 git 拉取代码，ca-certificates 访问 HTTPS 仓库与镜像仓库。
FROM alpine:3.20
LABEL authors="kouleen.china@gmail.com"
RUN apk add --no-cache git ca-certificates tzdata && rm -rf /var/cache/apk/*

WORKDIR /app
ENV TZ=Asia/Shanghai \
    SHIPYARD_HTTP_ADDR=:8080 \
    SHIPYARD_DB_PATH=/data/shipyard.db \
    SHIPYARD_WORK_DIR=/data/repos

COPY --from=builder /app/shipyard /app/shipyard
EXPOSE 8080
CMD ["/app/shipyard"]
