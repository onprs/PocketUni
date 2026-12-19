# PocketUni

纯 Go 实现的第二课堂（口袋校园）原生 HTTP 协议库、离线签名原语集、自动抢活动引擎与跨语言桥接内核，零第三方依赖。支持作为 Go 模块直接集成，或通过 Android/iOS 原生库、C-ABI 动态库、WASM 纯计算模块与独立 CLI/Sidecar 接入任意编程体系。

## 功能概览

- **身份验证与会话管理**：学校列表查询、精确解析（`ResolveSchool`）、账号登录（保留设备标识）、单飞自动续期、可插拔会话存储（`SessionStore`）与登录态变更回调；触发手机号确认时通过 `MobileVerificationRequiredError` 保留完整引导响应。
- **服务端时钟校准**：基于 `/apis/system/time` 计算本地与服务端时间偏移（`CalibrateTime`），自动联动 `X-Sign` 签名时间戳与自动抢活动触发时刻。
- **活动与第二课堂学分全覆盖**：覆盖 35 个已验证平台接口，包括活动筛选字典、列表、详情、基础信息、报名材料校验与提交、签名报名、取消/取消申请、收藏、我的活动、管理的活动、待签到/待签退、公告、成员、评价、学分总览/模块/明细以及 `Raw` 扩展调用。
- **实时自动抢活动引擎（`grab`）**：独立子包，支持指定活动 ID 或轮询列表筛选、按报名开始时间准点触发、失败自动重试、报名材料自动提交、演练模式与事件流推送。
- **跨语言与移动端多形态接入**：通过统一 JSON-Envelope 命令总线与后台任务事件流（`bridge`），同时提供移动端 `gomobile` 门面（`adapters/mobile`，支持宿主注入 OkHttp/URLSession、安全存储与事件回调）、极简 C-ABI 原生库（`adapters/cabi`，兼容 Flutter `dart:ffi` / Android `jniLibs` / iOS `XCFramework` / Python / Node.js / Rust / C#）、WASM 纯离线计算入口（`adapters/wasm`）及独立 Sidecar（`cmd/pocketuni-bridge`，支持 HTTP/Unix Socket + SSE 与 stdio NDJSON）。
- **Android 根证书自动适配**：在 Android 平台自动补充加载 `/apex/com.android.conscrypt/cacerts` 系统根证书目录，并支持按需附加自定义 PEM 根证书与代理。
- **版本化契约与测试向量**：随库提供 [spec/v1](spec/v1/)（平台 35 接口 OpenAPI 3.1、Sidecar OpenAPI 3.1、JSON Schema、签名/协议/业务流规范与 6 组跨语言一致性黄金向量）。

## 系统要求

- Go `1.22+`
- 构建 C-ABI 原生库时需要对应平台的 C 编译器（Linux/macOS 使用 `gcc`/`clang`，Windows 使用 MinGW-w64）
- 构建 Android / iOS 原生产物时需要 Android NDK（Android 15+ 16KB 页对齐需 NDK r28+）或 macOS Xcode（以及可选 `gomobile`）

## 安装与使用

### 1. Go 原生模块

```bash
go get github.com/onprs/PocketUni
```

```go
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/grab"
)

func main() {
	ctx := context.Background()
	client := pocketuni.NewClient(pocketuni.Config{
		Device:       "pc",
		SessionStore: pocketuni.NewMemorySessionStore(),
	})
	defer client.Close()

	school, err := client.ResolveSchool(ctx, "你的学校")
	if err != nil {
		log.Fatal(err)
	}
	if _, err := client.Login(ctx, pocketuni.LoginRequest{
		UserName: "你的账号",
		Password: "你的密码",
		SID:      school.ID,
	}); err != nil {
		log.Fatal(err)
	}
	_, _ = client.CalibrateTime(ctx)

	result, err := client.ListActivities(ctx, pocketuni.ActivityListQuery{
		Page: 1, Limit: 10, Status: 1, Sort: 1,
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(result.List))

	summary, err := grab.Run(ctx, client, grab.Config{
		IDs:           []int64{123456789},
		RetryInterval: 100 * time.Millisecond,
		RetryWindow:   5 * time.Second,
		DryRun:        true,
		Once:          true,
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%+v\n", summary)
}
```

### 2. 命令行工具（`cmd/pocketuni`）

从 [GitHub Releases](https://github.com/onprs/PocketUni/releases) 下载对应平台预编译包，或通过 Go 安装：

```bash
go install github.com/onprs/PocketUni/cmd/pocketuni@latest
```

在工作目录创建 `.env` 文件（也支持通过 `POCKETUNI_SCHOOL` / `POCKETUNI_SCHOOL_ID`、`POCKETUNI_USERNAME`、`POCKETUNI_PASSWORD`、`POCKETUNI_DEVICE` 环境变量直接配置）：

```dotenv
school=你的学校
username=你的账号
password=你的密码
```

常用命令示例：

```bash
pocketuni login
pocketuni schools --query 你的学校
pocketuni activities --status 1 --sort 1 --limit 10
pocketuni activity 123456789
pocketuni join --answers answers.json 123456789
pocketuni cancel 123456789
pocketuni cancel-apply --reason "时间冲突" 123456789
pocketuni my
pocketuni credit --details
pocketuni grab --title 讲座 --dry-run --once
pocketuni logout
```

CLI 默认在系统缓存目录保存并复用会话，可通过 `--session <路径>` 指定路径或 `--no-session` 禁用。

### 3. 跨语言 Sidecar 与子进程（`cmd/pocketuni-bridge`）

```bash
go install github.com/onprs/PocketUni/cmd/pocketuni-bridge@latest
```

- **HTTP / Unix Socket + SSE Sidecar 模式**（默认仅监听 `127.0.0.1:18775`，监听非回环地址时必须设置 `--token` 或 `POCKETUNI_BRIDGE_TOKEN`，完整 OpenAPI 见 [spec/v1/bridge-openapi.yaml](spec/v1/bridge-openapi.yaml)）：
  ```bash
  pocketuni-bridge serve --listen 127.0.0.1:18775
  # Unix Socket（Linux / macOS）
  pocketuni-bridge serve --listen unix:///tmp/pocketuni-bridge.sock
  ```
  主要端点：`GET /healthz`、`GET /v1/meta`、`POST /v1/engines`、`DELETE /v1/engines/{handle}`、`POST /v1/invoke`、`POST /v1/cancel`、`POST /v1/jobs`、`DELETE /v1/jobs/{jobID}`、`GET /v1/jobs/{jobID}/events` 与 `GET /v1/jobs/{jobID}/stream`（SSE）。
- **stdio NDJSON 子进程模式**（适合 Python / Node.js / Electron / Tauri）：
  ```bash
  pocketuni-bridge stdio
  ```
  向标准输入逐行发送 `{"api_version":"v1","call_id":"c1","method":"meta.info"}`，可随时发送 `{"method":"bridge.cancel","payload":{"call_id":"c1"}}` 取消在途请求。
- **Docker Sidecar 容器**（克隆仓库后构建）：
  ```bash
  docker build -t pocketuni-bridge .
  docker run -p 18775:18775 -e POCKETUNI_BRIDGE_TOKEN=your-secret-token pocketuni-bridge
  ```

### 4. 移动端与进程内 FFI / WASM 接入

- **C-ABI 原生库**（适用 iOS Swift、Android Kotlin/JNI、Flutter `dart:ffi`、React Native、Python `ctypes`、Node.js `koffi`、Rust、C#）：头文件位于 [adapters/cabi/include/pocketuni.h](adapters/cabi/include/pocketuni.h)，仅导出 `pocketuni_abi_version`、`pocketuni_runtime_new`、`pocketuni_runtime_free`、`pocketuni_invoke`、`pocketuni_cancel`、`pocketuni_bytes_free` 六个函数。Flutter 绑定参考见 [examples/flutter/pocketuni_ffi.dart](examples/flutter/pocketuni_ffi.dart)。
- **Android / iOS `gomobile` 门面**：包路径 `github.com/onprs/PocketUni/adapters/mobile`，支持 `Hooks` 注入宿主 HTTP 传输、安全会话存储与实时事件回调。
- **WASM 纯计算入口**：包路径 `github.com/onprs/PocketUni/adapters/wasm`，开放无网络依赖的 `X-Sign` 生成/校验、报名材料校验、北京时间解析、时钟偏移计算与重试分类。

跨平台与移动端原生构建命令见 [docs/development/cross-language-build.md](docs/development/cross-language-build.md)。

## 公开包与契约一览

- `github.com/onprs/PocketUni`：核心客户端 `Client`、`SessionStore`、`Signer` 与全部 35 个平台接口封装。
- `github.com/onprs/PocketUni/grab`：独立自动抢活动调度引擎。
- `github.com/onprs/PocketUni/bridge`：跨语言 JSON-Envelope 命令总线 `Engine`、句柄注册表 `Registry`、宿主 Hooks 与托管后台任务事件流。
- `github.com/onprs/PocketUni/adapters/mobile`：面向 `gomobile bind` 的 Android / iOS 绑定层。
- `github.com/onprs/PocketUni/adapters/cabi`：C-ABI 原生共享/静态库导出入口。
- `github.com/onprs/PocketUni/adapters/wasm`：WASM（`wasip1` / `js`）纯计算入口。
- `github.com/onprs/PocketUni/pocketunitest`：覆盖全部 35 个接口的集成测试 Mock 服务构造辅助。
- `spec/v1/`：[platform-openapi.yaml](spec/v1/platform-openapi.yaml)、[bridge-openapi.yaml](spec/v1/bridge-openapi.yaml)、[schema/](spec/v1/schema/) 与 [vectors/](spec/v1/vectors/)。

## 许可证

本项目采用 [MIT License](LICENSE) 开源许可。
