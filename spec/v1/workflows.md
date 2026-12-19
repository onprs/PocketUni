# 核心业务流规范

本文档定义 PocketUni 多步骤业务流程的跨语言统一语义，避免不同语言 SDK 在登录续期、报名材料提交和自动抢活动中产生差异。

## 1. 学校识别与登录流程

### 1.1 学校解析（`ResolveSchool` / `FindSchools`）

1. 调用 `GET /uc/school/list` 获取全量学校列表。
2. **模糊查询（`FindSchools`）**：对关键词去除首尾空白并转小写；为空时返回全量列表；否则匹配 `name` 或 `short` 包含关键词（不区分大小写）的学校。
3. **精确解析（`ResolveSchool`）**：
   - 输入为空白时返回参数错误。
   - 按 `name` 去除首尾空白后不区分大小写精确匹配。
   - 未命中时可附带最多 5 条名称包含关键词的候选提示，返回错误。

### 1.2 账号登录（`Login`）

1. 前置校验：`userName` 非空白、`password` 非空、`sid != 0`。
2. 若未指定 `device`，默认使用 `"pc"`（移动端建议显式指定 `"android"` 或 `"ios"`）。
3. 请求 `POST /uc/user/login`。
4. 若响应 `data.token` 为空，返回错误。
5. 若响应 `data.sid == 0`，回退填充为请求时的 `sid`。
6. 若 `data.mobileLogin.needCheck == true`：
   - **禁止丢弃响应体**，须返回携带完整 `LoginResult`（含脱敏手机号等引导字段）的 `MobileVerificationRequiredError`，不写入有效登录会话。
7. 正常登录成功后，更新内存会话并调用 `SessionStore.Save`（若已配置），同时记录用于自动续期的凭据与原始 `device`/`type`。

### 1.3 自动重登（Single-Flight Relogin）

当需鉴权请求返回登录失效错误（见 [errors.md](./errors.md)）且满足以下全部条件时，客户端自动触发一次重登并重放当前请求：

- `autoRelogin` 为启用状态
- 客户端持有可用登录凭据（`username`、`password`、`sid`）
- 当前请求非退出接口且未禁用重登
- 同一请求最多自动重登重放 1 次

并发保护要求：

- 使用互斥锁/单飞机制串行化重登。
- 进入重登锁后，对比当前会话 `token` 与触发失败时携带的 `oldToken`：若两者已不同，说明并发请求已完成刷新，直接复用新会话重放请求，避免重复调用登录接口。
- 重登时必须沿用首次登录记录的 `device` 与 `type`。

## 2. 活动报名与材料校验流程（`JoinActivity`）

带材料检查的完整报名遵循三步顺序：

1. 调用 `POST /activity/join-material/info` 获取材料字段定义 `fields`。
2. 若 `len(fields) > 0`：
   - 若调用方未提供任何答案，返回 `MaterialsRequiredError(activityID, fields)`，不提交材料也不调用报名接口。
   - 按 [materials.json](./vectors/materials.json) 规则校验并补齐答案：
     - 按 `field.id == answer.mid` 匹配；未提供但非必填的字段自动补齐空答案 `{mid: field.id, textVal: "", attach: []}`。
     - `attach` 为 `null` 时归一化为空数组 `[]`。
     - 当 `field.must != 0` 时：
       - `field.type == 3`（附件类型）：要求 `len(attach) > 0`。
       - 其他类型（单行/多行文本）：要求 `trim(textVal) != ""`。
     - 任一必填项缺失即返回校验错误，不发请求。
   - 调用 `POST /apis/activity/add-material` 提交归一化后的 `userInfos`。
3. 调用 `POST /apis/activity/join`（必须附带 `X-Sign` 请求头）。

仅发送签名报名而不拉取/提交材料的底层方法记为 `JoinRaw`。

## 3. 自动抢活动状态机（`AutoGrab`）

抢活动属于上层可选引擎（移动端可选择仅接入核心协议层，或交由独立服务端/桌面守护进程运行）。

### 3.1 发现模式

- **指定 ID 模式（`IDs` 非空）**：对去重后的有效正整数 ID 列表逐一拉取详情；全部进入终态且任务协程完成后退出。
- **列表轮询模式（`IDs` 为空）**：按 `PollInterval` 周期调用 `POST /apis/activity/list`，按 `TitleContains`（全部包含，不区分大小写）、`ExcludeTitleContains`（任一包含即排除，不区分大小写）和自定义过滤器筛选。列表项状态为 `"已结束"` 时标记忽略并计入 `IgnoredEnded`。

### 3.2 活动评估与前置跳过条件

获取活动详情后，按顺序执行以下判定（均使用校准后时间 `now = client.Now()`）：

1. `userStatus.hasJoin == true` → 跳过（已报名）
2. `baseInfo.statusName == "已结束"` → 跳过（活动已结束）
3. `baseInfo.joinType == 3` → 跳过（活动无需报名）
4. `buttonInfo[1].event` 属于 `{"cancel", "evaluate", "signIn", "signOut", "cancel_apply"}` → 跳过（当前活动不可报名）
5. `baseInfo.allowUserCount > 0 && baseInfo.joinUserCount >= baseInfo.allowUserCount` → 跳过（名额已满）
6. 解析 `joinStartTime` 与 `joinEndTime`（按 UTC+8）：
   - `joinStartTime` 无效时：若 `buttonInfo[1].event == "join"`，取 `joinStart = now`；否则跳过（报名时间无效）。
   - `joinEndTime` 无效或不晚于 `joinStart` 时，取 `joinEnd = joinStart + retryWindow`。
   - 若 `now > joinEnd` → 跳过（报名已截止）。
7. 计算触发时刻 `triggerAt = max(now, joinStart - preStart)`；若已过 `joinStart`，立即触发（`triggerAt = now`）。
8. 拉取并准备报名材料：材料缺失或提供者报错时触发 `material_required` 事件并终止该活动任务。

### 3.3 触发、演练与重试

- `Once == true` 且 `joinStart > now`：仅发出 `scheduled` 计划事件，不阻塞等待。
- `DryRun == true`：到达 `triggerAt` 后发出 `dry_run` 事件，不提交材料也不调用报名接口。
- 真实报名循环：
  - 重试截止时刻 `deadline = min(max(now, joinStart) + retryWindow, joinEnd)`（不早于 `baseTime`）。
  - 若需要材料且尚未提交成功，先调用 `SubmitJoinMaterial`；提交成功后标记 `materialSubmitted = true`，后续重试直接调用 `JoinRaw`。
  - 每次尝试受 `JoinTimeout` 限制，失败时先发出 `attempt_failed` 事件。
  - 若错误**不可重试**（见 [errors.md](./errors.md) 与 [grab_retry.json](./vectors/grab_retry.json)）、已超过 `deadline` 或达到 `MaxAttempts`，则标记 `failed` 退出；否则等待 `RetryInterval` 后重试。
