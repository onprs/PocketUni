# 跨平台与移动端原生构建指南

本文档面向仓库维护者与需要自行构建跨端产物的开发者。

## 1. 本地全量测试与跨语言验收

Linux / macOS：

```bash
go vet ./...
go test -race -count=1 ./...

# 构建 Sidecar 与 C-ABI 共享库，运行 Python 黑盒跨语言验收
./scripts/build-mobile.sh sidecar
./scripts/build-mobile.sh desktop

# Linux
POCKETUNI_BRIDGE_BIN=./dist/pocketuni-bridge \
POCKETUNI_CABI_LIB=./dist/cabi-linux-$(go env GOARCH)/libpocketuni.so \
python3 tests/crosslang/test_conformance.py

# macOS
POCKETUNI_BRIDGE_BIN=./dist/pocketuni-bridge \
POCKETUNI_CABI_LIB=./dist/cabi-darwin-$(go env GOARCH)/libpocketuni.dylib \
python3 tests/crosslang/test_conformance.py
```

Windows PowerShell：

```powershell
go vet ./...
go test -count=1 ./...
.\scripts\build-windows.ps1 -Target sidecar
$env:POCKETUNI_BRIDGE_BIN = ".\dist\pocketuni-bridge.exe"
python tests\crosslang\test_conformance.py
```

## 2. 移动端原生产物构建

- **Android 多 ABI C-ABI 动态库（`jniLibs`）**：需配置 `ANDROID_NDK_HOME`（Android 15+ 16KB 页对齐需 NDK r28+）：
  ```bash
  ./scripts/build-mobile.sh android
  ```
- **Android `gomobile` AAR**（需 `gomobile` 与 NDK）：
  ```bash
  ./scripts/build-mobile.sh gomobile-android
  ```
- **iOS `XCFramework`（C-ABI 或 `gomobile`）**：需在 macOS + Xcode 环境执行：
  ```bash
  ./scripts/build-mobile.sh ios
  ./scripts/build-mobile.sh gomobile-ios
  ```
- **WASM 纯计算模块（`wasip1` & `js`）**：
  ```bash
  ./scripts/build-mobile.sh wasm
  ```

## 3. 实网联调验证（仅维护环境）

默认所有测试均使用本地 Mock 服务，不发起真实网络请求。若需使用本地 `.env` 账号对真实平台做只读接口与 `X-Sign` 联调：

```bash
POCKETUNI_LIVE=1 go test -v -run TestLiveEnv .
```
