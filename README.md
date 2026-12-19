# PocketUni

适配第二课堂（口袋校园）的 Go 封包与命令行工具，提供账号登录、活动查询、报名管理、学分明细与实时活动自动抢能力。

## 功能

- 学校识别与账号登录，自动维护登录状态
- 活动列表筛选、详情、报名材料、签名报名、取消报名与取消申请
- 收藏、我的活动、我管理的活动、活动公告、成员与评价
- 待签到/待签退列表、活动筛选字典
- 第二课堂学分总览、模块与活动类学分明细
- 实时自动抢：轮询发现新活动或指定活动 ID，按报名开始时间触发，失败自动重试，支持报名材料、演练模式与事件回调
- `Raw` 方法调用扩展接口

## 环境要求

Go 1.22 及以上版本。

## 安装

命令行工具：

```bash
go install github.com/onprs/PocketUni/cmd/pocketuni@latest
```

作为依赖：

```bash
go get github.com/onprs/PocketUni
```

## 配置

复制 `.env.example` 为 `.env` 并填写：

```dotenv
school=你的学校
username=你的账号
password=你的密码
```

支持用学校 ID 替代学校名称：

```dotenv
schoolId=你的学校ID
```

学校名称或 ID 可通过 `pocketuni schools --query 学校名称` 查询。

环境变量可覆盖 `.env` 中的配置：`POCKETUNI_SCHOOL`、`POCKETUNI_SCHOOL_ID`、`POCKETUNI_USERNAME`、`POCKETUNI_PASSWORD`、`POCKETUNI_ENV`。`.env` 已加入 `.gitignore`。

## 命令行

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
```

自动抢活动：

```bash
# 演练扫描一轮，不提交报名
pocketuni grab --dry-run --once
# 按名称监控并演练
pocketuni grab --title 讲座 --dry-run
# 指定活动并真实报名
pocketuni grab --id 123456789 --answers answers.json
# 监控新活动并直接报名
pocketuni grab --title 志愿 --poll 1s --retry-interval 100ms
```

`grab` 常用参数：

- `--id` 指定活动 ID，可重复
- `--title` / `--exclude` 按名称包含/排除匹配，可重复
- `--category` 活动分类 ID
- `--poll` 列表轮询间隔，默认 `1s`
- `--retry-interval` 重试间隔，默认 `100ms`
- `--retry-window` 重试窗口，默认 `5s`
- `--max-attempts` 最大尝试次数，0 表示窗口内不限
- `--pre-start` 提前尝试时间，默认 `0`
- `--dry-run` 演练，不向平台提交报名或材料
- `--once` 只扫描一轮
- `--answers` 报名材料答案 JSON
- `--json` 按行输出事件 JSON

命令行参数放在位置参数之前，例如 `pocketuni join --answers answers.json <活动ID>`。

报名材料答案示例：

```json
[
  {"mid": 123, "textVal": "张三", "attach": []},
  {"mid": 456, "textVal": "", "attach": [{"id": 789, "url": ""}]}
]
```

字段 `mid` 来自 `pocketuni activity <活动ID>` 的输出；附件字段的 `id` 为平台上传接口返回的附件 ID。

## 作为库使用

```go
package main

import (
    "context"
    "fmt"
    "log"

    pocketuni "github.com/onprs/PocketUni"
)

func main() {
    ctx := context.Background()
    creds, err := pocketuni.LoadCredentials(".env")
    if err != nil {
        log.Fatal(err)
    }
    client := pocketuni.NewClient(pocketuni.Config{})
    school, err := client.ResolveSchool(ctx, creds.School)
    if err != nil {
        log.Fatal(err)
    }
    if _, err := client.Login(ctx, pocketuni.LoginRequest{
        UserName: creds.Username,
        Password: creds.Password,
        SID:      school.ID,
    }); err != nil {
        log.Fatal(err)
    }

    result, err := client.ListActivities(ctx, pocketuni.ActivityListQuery{
        Page: 1, Limit: 10, Status: 1, Sort: 1,
    })
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(len(result.List))
}
```

自动抢活动：

```go
summary, err := client.AutoGrab(ctx, pocketuni.GrabConfig{
    IDs:           []int64{123456789},
    RetryInterval: 100 * time.Millisecond,
    RetryWindow:   5 * time.Second,
    OnEvent: func(ev pocketuni.GrabEvent) {
        fmt.Println(ev.Type, ev.ActivityID, ev.Message)
    },
})
```

未设置 `Once` 时，`AutoGrab` 持续运行到 `ctx` 取消；`IDs` 为空时通过 `Query` 轮询活动列表发现新活动。报名材料可通过 `MaterialAnswers` 或 `MaterialProvider` 提供。

封包同时提供 `Raw` 方法调用尚未封装的接口：

```go
data, err := client.Raw(ctx, pocketuni.RawRequest{
    Method: "POST",
    Path:   "/apis/activity/collect/add",
    Body:   map[string]any{"activityId": 123456789},
})
```

## 时间说明

平台活动时间按北京时间（UTC+8）解析。自动抢按本机时钟触发；运行设备建议开启系统时间同步。`SyncServerTime` 可估算本机与服务端的时间偏差。
