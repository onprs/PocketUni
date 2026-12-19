# syntax=docker/dockerfile:1

FROM golang:1.24-alpine AS builder
WORKDIR /src

COPY go.mod ./
RUN go mod download

COPY . .

ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/onprs/PocketUni/bridge.BuildVersion=${VERSION}" -o /out/pocketuni-bridge ./cmd/pocketuni-bridge

FROM alpine:3.21
RUN apk add --no-cache ca-certificates && adduser -D -u 10001 pocketuni
COPY --from=builder /out/pocketuni-bridge /usr/local/bin/pocketuni-bridge

USER pocketuni
EXPOSE 18775

# 监听 0.0.0.0 时必须通过环境变量 POCKETUNI_BRIDGE_TOKEN 或参数 --token 配置访问令牌。
ENTRYPOINT ["/usr/local/bin/pocketuni-bridge"]
CMD ["serve", "--listen", "0.0.0.0:18775"]
