# X-Sign 签名算法规范

活动报名接口（`POST /apis/activity/join`）要求在 HTTP 请求头中携带 `X-Sign`。本文档规定了跨语言实现所需的完整算法细节。

## 1. 算法概览

- **对称加密**：AES-128-CBC
- **填充方式**：PKCS#7（块大小 16 字节）
- **输出编码**：标准 Base64（RFC 4648，保留 `=` 填充）
- **最终格式**：

```text
X-Sign = Base64( IV[16 bytes] || AES-128-CBC-PKCS7(Key, IV, UTF8(PayloadJSON)) )
```

## 2. 密钥与参数

### 2.1 默认密钥（16 字节）

- 十进制字节数组：
  `[121, 121, 0, 19, 5, 49, 2, 43, 13, 17, 11, 9, 4, 29, 60, 11]`
- 十六进制表示：
  `797900130531022b0d110b09041d3c0b`

SDK 应允许调用方在配置中覆盖密钥以应对后续变更，且须校验密钥长度符合 AES 要求（16 / 24 / 32 字节，默认 16 字节）。

### 2.2 明文载荷（Payload JSON）

明文为紧凑 JSON 对象（无额外空白，推荐按字段顺序序列化）：

```json
{"echo":"<16位随机串>","timestamp":"<秒级Unix时间戳>","client":"web"}
```

字段约束：

| 字段 | 类型 | 约束 |
| --- | --- | --- |
| `echo` | `string` | 长度固定 16，字符集 `ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789`（62 个 ASCII 字符） |
| `timestamp` | `string` | 十进制整数字符串，表示当前 Unix 秒级时间戳（启用时间校准时应加上 `clockOffset`） |
| `client` | `string` | 客户端标识，默认 `"web"`，允许通过配置覆盖 |

### 2.3 随机性要求

1. **Echo 生成**：使用密码学安全随机数生成器（CSPRNG）。若采用单字节取模映射 62 字符集，应使用拒绝采样（丢弃 `byte >= 248`，因为 $62 \times 4 = 248$）消除分布偏差。
2. **IV 生成**：每次签名独立生成 16 字节密码学安全随机 IV，禁止复用。

## 3. 生成步骤

1. 生成 16 字符随机串 `echo`。
2. 构造紧凑 UTF-8 JSON 字节串 `plaintext`：`{"echo":"...","timestamp":"...","client":"web"}`。
3. 计算 PKCS#7 填充长度 `padLen = 16 - (len(plaintext) % 16)`（范围 `1..16`），在明文末尾追加 `padLen` 个值为 `byte(padLen)` 的字节。
4. 生成 16 字节随机 `iv`。
5. 使用 `AES-128-CBC(key, iv)` 加密填充后的明文得到 `ciphertext`。
6. 拼接 `iv || ciphertext` 并做标准 Base64 编码，写入 `X-Sign` 请求头。

## 4. 解密与校验步骤（供测试与 Mock 服务端使用）

1. 对 `X-Sign` 执行标准 Base64 解码，得到 `raw`。
2. 校验 `len(raw) >= 32` 且 `(len(raw) - 16) % 16 == 0`。
3. 拆分 `iv = raw[0:16]`，`ciphertext = raw[16:]`。
4. 使用 `AES-128-CBC(key, iv)` 解密得到 `padded`。
5. 取末字节 `padLen = padded[len(padded)-1]`，校验 `1 <= padLen <= 16` 且末尾 `padLen` 个字节全部等于 `padLen`，去除填充得到 `plaintext`。
6. JSON 反序列化为 `{echo, timestamp, client}`，校验：
   - `len(echo) == 16` 且全部字符属于 62 字符字母数字表
   - `timestamp` 可解析为有效整数，且与当前服务端时间差在允许窗口内（Mock 校验通常为 $\pm 10\text{s}$）
   - `client` 非空（默认 `"web"`）

## 5. 一致性测试向量

确定性加密/解密测试向量与非法输入向量见 [x_sign.json](./vectors/x_sign.json)。各语言 SDK 均须支持注入确定性 `iv`/`echo`/`timestamp`（或自定义随机源与时钟）以复现并验证测试向量。
