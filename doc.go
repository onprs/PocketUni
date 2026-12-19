// Package pocketuni 提供第二课堂（口袋校园）平台的纯 Go 原生协议客户端、离线签名原语与跨语言桥接内核。
//
// 核心包零第三方依赖且不耦合本地文件或环境变量，支持自定义 HTTP 传输、可插拔会话存储、
// 服务端时钟偏移校准以及 Android 14+ 系统根证书自动补扫。
// 扩展包：
//   - github.com/onprs/PocketUni/grab：自动抢活动调度引擎
//   - github.com/onprs/PocketUni/bridge：跨语言 JSON-Envelope 命令总线与后台任务事件流
//   - github.com/onprs/PocketUni/adapters/mobile：Android AAR / iOS XCFramework gomobile 门面
//   - github.com/onprs/PocketUni/adapters/cabi：C-ABI 共享库/静态库导出入口
//   - github.com/onprs/PocketUni/adapters/wasm：WASM 纯离线计算入口
//   - github.com/onprs/PocketUni/pocketunitest：全接口 Mock 集成测试辅助
package pocketuni
