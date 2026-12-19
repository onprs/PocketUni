# PocketUni

适配第二课堂（口袋校园）的 Go 封包，提供可复用的业务接口与实时活动自动抢能力。

## 当前状态

项目处于初始化阶段，功能接口尚未实现。

## 配置

复制 `.env.example` 为 `.env`，填写第二课堂账号与密码：

```dotenv
username=你的账号
password=你的密码
```

`.env` 仅用于本地运行与测试，不会提交到仓库。

## 开发

```bash
go mod download
go test ./...
```
