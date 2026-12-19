# 贡献指南

欢迎为 PocketUni 提交协议补充、问题修复、跨端适配改进或接入示例。

## 基本原则

1. **契约先行**：新增或调整平台接口、桥接方法或错误码时，先同步更新 `spec/v1/`（OpenAPI、JSON Schema、规范文档与 `vectors/`），再更新 Go 核心与 `bridge` 分发。
2. **错误码一致**：`errors.go` 中的稳定错误码常量须与 `spec/v1/schema/error.schema.json` 保持完全一致（CI 自动校验）。
3. **单一内核复用**：所有跨端形态（`adapters/mobile`、`adapters/cabi`、`adapters/wasm`、`cmd/pocketuni-bridge`）均委托给 `bridge`，保持零协议重复实现。
4. **跨平台兼容**：代码、脚本与路径处理需同时兼容 Linux、macOS 与 Windows，遵循 `.editorconfig`（UTF-8 / LF）。

## 提交前验证

详细构建与跨语言黑盒验收命令见 [docs/development/cross-language-build.md](./docs/development/cross-language-build.md)。
