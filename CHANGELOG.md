# 更新日志

本文件记录 PocketUni 的所有重要变更。

## [0.2.0] - 2026-12-19

### 新增

- 统一跨语言桥接总线 `bridge`（JSON-Envelope 命令分发、整数句柄注册表 `Registry`、`Cancel(callID)` 协作式取消、宿主传输/会话存储/事件流 Hooks 及托管后台抢活动任务推拉双模事件流）。
- 移动端 `gomobile` 门面 `adapters/mobile`、极简 C-ABI 原生库 `adapters/cabi`（含洁净头文件 `adapters/cabi/include/pocketuni.h`）与 WASM 纯计算入口 `adapters/wasm`（`wasip1` / `js`）。
- 跨语言单二进制桥接程序 `cmd/pocketuni-bridge`（支持 HTTP/Unix Socket + SSE 与 `Last-Event-ID` 断点续传、stdio NDJSON）与 `Dockerfile`。
- Android 14+ Conscrypt APEX 系统根证书自动补扫（`rootca_android.go`）及代理、自定义 PEM 根证书配置支持。
- 公开全接口 Mock 集成测试包 `pocketunitest`、跨平台构建脚本（`scripts/build-mobile.sh`、`scripts/build-windows.ps1`）及 Flutter/Python/TypeScript 接入示例。
- 版本化契约目录 `spec/v1/`：包含平台 35 接口 OpenAPI 3.1、Sidecar HTTP/SSE OpenAPI 3.1、JSON Schema、签名/协议/业务流/错误规范文档及 6 组跨语言一致性测试向量。
- Go 核心新增 `SessionStore` 会话持久化抽象、`OnSessionChange` 回调、`CalibrateTime` 时钟偏移校准、`MobileVerificationRequiredError`、`TransportError`、`ProtocolError`、`ErrInvalidArgument` 及可配置签名器与设备标识。
- CLI 新增 `version` 与 `logout` 命令、按服务端地址隔离的本地会话缓存与失效自动重登（`--session` / `--no-session`）、`--device` 参数及 `grab --sync-time` 自动时钟校准。
- MIT 许可证、`.editorconfig` 与跨平台 GitHub Actions CI/Release 工作流。

### 改进

- 将自动抢活动引擎独立拆分为 `grab` 子包，将 `.env` 与本地会话文件存储移入 `internal/`，保持核心协议客户端零本地文件与环境变量耦合。
- 统一桥接错误码映射、活动 ID 字段别名校验与 `Engine` 关闭生命周期控制。

### 修复

- 修复自动重登流程硬编码覆盖登录 `device` 与 `type` 的问题，并防止并发登出后会话复活。
- 修复触发手机号验证或自动重登失败时丢弃原始错误详情的问题。
- 修复自动抢活动与 `X-Sign` 未应用服务端时钟偏移补偿的问题。
- 修复后台抢活动任务单活动失败误标整个任务结束及全非法活动 ID 退化为全量轮询的问题。

## [0.1.0] - 2026-12-19

### 新增

- 初始版本：第二课堂（口袋校园）Go 封包、活动查询、签名报名、学分明细、自动抢活动与命令行工具。
