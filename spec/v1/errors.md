# 错误模型与分类规范

所有语言 SDK 应映射出语义一致的结构化错误层次，便于上层业务与移动端 UI 做精准分流（例如自动跳转登录、弹出报名材料表单、触发手机号验证页或决定是否重试）。

## 1. 标准错误层次

| 错误类型 | 触发场景 | 必备字段 |
| --- | --- | --- |
| `TransportError` | DNS、TCP/TLS 连接失败、连接重置、请求超时或上下文取消 | `method`, `path`, `cause`, `timeout`, `canceled` |
| `ProtocolError` | HTTP 2xx 但响应体不是有效 JSON，或响应体反序列化为目标模型失败 | `httpStatus`, `message`, `cause` |
| `APIError` | 服务端返回 `code != 0`，或非 2xx HTTP 状态 | `code` (int), `message` (string), `httpStatus` (int) |
| `UnauthorizedError` | 需鉴权接口返回登录失效，且无法自动续期或续期后仍失效 | 包装 `APIError`（或携带 `code`, `message`, `httpStatus`） |
| `MaterialsRequiredError` | `JoinActivity` 发现活动有报名材料字段但未提供答案 | `activityId` (int64), `fields` (`JoinMaterialField[]`) |
| `MobileVerificationRequiredError` | `Login` 响应中 `mobileLogin.needCheck == true` | `result` (`LoginResult`, 包含 `mobileLogin` 等完整信息) |

## 2. 常见平台错误码与语义

| 判据 | 含义 | 处理建议 |
| --- | --- | --- |
| `code == 401` 或 `lowercase(message)` 包含 `"please login"` | 会话失效 / 未登录 | 尝试单飞自动重登；若仍失败抛出 `UnauthorizedError` 并清理/引导重新登录 |
| `code == 9405` | 活动不存在 | 不可重试，直接终止当前活动操作 |
| `httpStatus == 429` 或 `code == 429` | 请求触发限流 | 抢活动场景下可按 `RetryInterval` 重试 |

## 3. 抢活动错误可重试性判定（`IsRetryableGrabError`）

各语言实现若包含自动抢活动能力，须遵循以下统一判定顺序（一致性向量见 [grab_retry.json](./vectors/grab_retry.json)）：

1. `err == nil` → `false`
2. 主动取消（`Canceled`） → `false`
3. 请求超时（`DeadlineExceeded` / `Timeout`） → `true`
4. 属于 `APIError` 时：
   - `httpStatus == 429` 或 `code == 429` → `true`
   - `lowercase(message)` 包含以下任一关键词 → `true`：
     - `未开始`、`未开放`、`还没开始`、`尚未开始`
     - `请稍后`、`稍后再试`、`请重试`、`频繁`、`繁忙`
     - `too many`、`系统异常`、`系统错误`、`网络异常`、`timeout`、`超时`
   - 其他 `APIError`（如 `活动已结束`、`活动不存在`、`名额已满`、`请更新到最新版本`） → `false`
5. 底层网络错误（`net.Error` / Socket / IO 临时错误） → `true`
6. 错误文本（转小写）包含 `eof`、`connection reset`、`connection refused`、`timeout`、`temporary failure` → `true`
7. 其余情况 → `false`
