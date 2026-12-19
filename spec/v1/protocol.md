# PocketUni 协议规范

本文档定义 PocketUni（第二课堂 / 口袋校园）客户端与服务端通信的语言无关协议约定，作为所有语言 SDK（Go、Dart/Flutter、Kotlin/Android 及后续扩展语言）的统一行为基线。

## 1. 基础端点与通用请求头

- **默认 Base URL**：`https://apis.pocketuni.net`
- **编码与传输**：HTTPS + UTF-8 JSON

每次请求应携带以下请求头：

| 请求头 | 必填 | 说明 |
| --- | --- | --- |
| `Accept` | 是 | `application/json` |
| `Content-Type` | 有请求体时必填 | `application/json` |
| `User-Agent` | 建议 | 标明客户端或 SDK 名称与版本，例如 `PocketUni-Go/0.2.0` |
| `Authorization` | 需鉴权接口必填 | `Bearer <token>:<sid>` |
| `X-Sign` | 签名接口必填 | 见 [signing.md](./signing.md)，当前用于 `POST /apis/activity/join` |

### 1.1 鉴权头格式

登录后服务端返回 `token` 与学校 ID `sid`（若响应中 `sid` 为 `0`，回退使用登录请求传入的 `sid`）。后续需鉴权请求统一使用：

```http
Authorization: Bearer <token>:<sid>
```

以下接口无需携带 `Authorization`：

- `GET /uc/school/list`
- `POST /uc/user/login`

## 2. 统一响应包络

服务端 JSON 响应采用统一包络结构：

```json
{
  "code": 0,
  "message": "成功",
  "msg": "",
  "data": {}
}
```

### 2.1 成功与错误判定

1. **非 JSON 响应**：
   - 若 HTTP 状态码在 `[200, 300)` 内，但响应体无法解析为有效 JSON，视为协议解码错误（错误码 `500`，保留 HTTP 状态码）。
   - 若 HTTP 状态码不在 `[200, 300)` 内且响应体非 JSON，返回 `APIError(code = httpStatus, httpStatus = httpStatus, message = statusText)`。
2. **错误文案提取**：优先取 `strings.TrimSpace(message)`；为空时回退至 `msg`。
3. **业务状态判定**：
   - 若 `code == 0` 且 HTTP 状态码不在 `[200, 300)` 内，将 `code` 归一化为 `httpStatus` 并判定失败。
   - 当且仅当 `code == 0` 且 HTTP 状态码在 `[200, 300)` 内时判定成功。
4. **操作类响应文案提取（`OperationResult`）**：
   - 默认取包络中的 `message`/`msg`。
   - 若 `data` 为 JSON 对象，且包含非空字符串 `data.msg` 或 `data.message`，优先取 `data.msg`，其次取 `data.message`。

## 3. 数据类型与兼容性约定

### 3.1 大整数 ID（64 位）

学校 ID（`sid`）与活动 ID（`activityId` / `id`）均为 64 位整数（例如 `208754666766336`、`379717063213057`）。

- Go / Kotlin / Swift / Dart(Native) 应使用 `int64` / `Long` / `int`。
- 运行在 JavaScript / Dart Web 环境时需注意 `2^53 - 1` 精度上限。

### 3.2 `IntBool` 容错布尔类型

服务端部分布尔标记在不同接口或版本间可能返回 `0`/`1`、`true`/`false`、`null` 或浮点数值。所有 SDK 必须按以下规则反序列化 `IntBool`：

- 视为 `false`（整数 `0`）：`null`、空字符串、`false`、`0`、`0.0`
- 视为 `true`（非零整数）：`true`（映射为 `1`）、任意非零整数或浮点截断值（通常为 `1`）
- 遇到无法解析的字符串、数组或对象时返回解码错误

对应一致性测试向量见 [int_bool.json](./vectors/int_bool.json)。

### 3.3 时间格式与时区

- 平台接口中的字符串时间（如 `joinStartTime`、`joinEndTime`、`startTime`、`endTime`、`createdAt`）均采用 `YYYY-MM-DD HH:mm:ss` 格式且**不带时区后缀**。
- 所有此类时间一律按 **北京时间（UTC+8，固定偏移 `+08:00`）** 解析。
- `LoginResult.deadline` 与 `GET /apis/system/time` 的 `timestamp` 为 Unix 秒级时间戳（UTC）。

### 3.4 时钟偏差校准（Clock Offset）

由于移动设备与本地主机系统时间可能偏离服务端时钟，SDK 应支持基于 `GET /apis/system/time` 计算本地与服务端时间偏差：

1. 记录发起请求前的本机时间 $t_0$ 与收到响应后的本机时间 $t_1$。
2. 取本机中点时间 $t_{\text{mid}} = t_0 + \frac{t_1 - t_0}{2}$。
3. 服务端返回整秒时间戳 $T_{\text{srv}}$，取该秒中点 $T_{\text{est}} = T_{\text{srv}} + 500\text{ms}$ 作为估计服务端时刻。
4. 偏差定义为 $\Delta = T_{\text{est}} - t_{\text{mid}}$。
5. 校准后的当前时间定义为 $t_{\text{calibrated}} = t_{\text{local}} + \Delta$。

校准后的时间应同时用于：

- `X-Sign` 签名中的 `timestamp`
- 自动抢活动调度中的报名开始倒计时与重试截止窗口计算

### 3.5 动态与扩展字段

平台部分接口在不同学校配置下字段存在差异（例如 `ActivityBaseInfo`、`ActivityBasicInfo`、`UserInfo.classInfos`、`TodoHome`、`CreditApplyHistory.list`）。

- 反序列化器必须忽略未知字段，禁止因服务端新增字段而失败。
- 对于需要透传或二次消费的场景，建议保留原始字段映射或提供 `Raw` 原始请求能力。

## 4. 会话管理与客户端抽象

面向移动端（Flutter / Android / iOS）与多租户服务端场景，各语言 SDK 应遵循以下设计约束：

1. **会话持久化抽象（`SessionStore`）**：提供可序列化会话对象（`token`、`sid`、`deadline`、`device`）及可插拔存储接口，供移动端对接系统安全存储（Keychain / EncryptedSharedPreferences / DataStore / `flutter_secure_storage`）。
2. **保留登录设备标识**：默认 `device` 可设为 `"pc"`，移动端可显式配置 `"android"` / `"ios"`；自动重登时必须沿用原登录时的 `device` 与 `type`，禁止覆盖。
3. **无本地环境耦合**：核心客户端禁止依赖 `.env` 文件或进程级环境变量；本地配置加载属于 CLI 或宿主应用层职责。
4. **可替换 HTTP 传输层**：支持注入自定义 HTTP 客户端/拦截器，便于移动端统一配置超时、代理、证书校验和请求取消。

## 5. 接口目录

完整请求与响应定义见 [platform-openapi.yaml](./platform-openapi.yaml)，当前涵盖 35 个已验证接口：

- **认证、学校与系统（8）**：`/uc/school/list`、`/uc/user/login`、`/uc/user/infocurr`、`/uc/user/exit`、`/uc/school/info`、`/apis/mapping/module`、`/apis/system/time`、`/apis/user/pc-info`
- **活动（22）**：`/apis/activity/list`、`/apis/mapping/data`、`/apis/activity/info`、`/activity/basic/info/{activityId}`、`/activity/join-material/info`、`/apis/activity/add-material`、`/apis/activity/join`、`/apis/activity/cancel`、`/apis/activity/cancel/apply`、`/apis/activity/collect/add`、`/apis/activity/collect/del`、`/apis/activity/collect/list`、`/apis/activity/myList/new`、`/apis/myManageEvent/list`、`/apis/activity/canSignList`、`/apis/todo/home`、`/apis/todo/signInTodo`、`/apis/todo/signOutTodo`、`/apis/activity/news/list`、`/apis/activity/member`、`/apis/activity/evaluate/list`、`/apis/activity/evaluate/add`
- **第二课堂学分（5）**：`/apis/credit/index`、`/apis/credit/activity`、`/apis/credit/apply`、`/apis/credit/activityList`、`/apis/credit/applyList`
