# zzc-check（Go 轻量检测与公开监测 CLI）

[![Go Reference](https://pkg.go.dev/badge/github.com/abcabc354/zzc-check.svg)](https://pkg.go.dev/github.com/abcabc354/zzc-check)

面向开发者与运维脚本的轻量 Go 单二进制 CLI 工具（零第三方依赖、纯标准库、无敏感配置文件），用于：

1. **查询公开监测与榜单**：直接读取 [中转查（zhongzhuancha.com）](https://zhongzhuancha.com/) 公开只读接口（`/api/transit/summary`、`/api/transit/sites`、`/api/transit/monitoring`），完整 72 小时可用率监测与比价榜可见 [中转查榜单页](https://zhongzhuancha.com/transit)（含 [GPT 中转榜](https://zhongzhuancha.com/transit/gpt) 与 [Claude 中转榜](https://zhongzhuancha.com/transit/claude)）；
2. **本地标准流式测活与失败归因**：对齐中转查「HTTP 200 不等于调用成功」的检测方法，对任意 OpenAI / Anthropic 兼容中转接口执行一次性轻量流式测活，输出结构化 JSON 与明确失败归因。

## 安全与边界

- **无敏感配置文件**：不提供也不读取包含明文 Key 的配置文件；`probe` 子命令仅从环境变量（默认 `ZZC_API_KEY`，可用 `--api-key-env` 指定）读取凭证，且绝不在标准输出、错误输出或 JSON 中回显凭证。
- **默认开启 SSRF 防护**：`probe` 默认仅允许公网 HTTPS 地址，阻止回环/内网/链路本地/CGNAT IP 解析，且禁止自动跟随带凭证的重定向（仅本地 mock 测试时可显式传入 `--allow-private`）。
- **单次测活边界**：`probe` 仅反映单次连通性、流式结束标记与随机校验词回显，不证明底层权重真伪，也不代表长期稳定性；需要查看多站点 72 小时真实调用趋势与三榜对比，可访问 [中转查监测与比价榜](https://zhongzhuancha.com/transit) 或 Python 开源审计仓 <https://github.com/abcabc354/zhongzhuancha-relay-audit>。

## 安装

```bash
go install github.com/abcabc354/zzc-check/cmd/zzc-check@latest
```

## 本地编译与测试

```bash
# 运行全部单元测试（离线 httptest，不消耗任何额度）
go test -v ./...

# 静态编译单二进制（零外部依赖）
CGO_ENABLED=0 go build -trimpath -o /tmp/zzc-check ./cmd/zzc-check
```

## 使用示例

### 1. 查询中转查近 24 小时公开监测汇总

```bash
zzc-check status
zzc-check status --json
```

### 2. 查询指定站点的 72 小时真实调用通道明细

```bash
zzc-check status --site micuapi --hours 72
```

### 3. 查询公开目录与 72 小时榜单

```bash
zzc-check sites --model Claude --sort availability --limit 10
zzc-check sites --invoice --sort availability --json
```

### 4. 对自己的中转接口执行标准流式测活（失败归因）

```bash
export ZZC_API_KEY="your-temporary-test-key"

# OpenAI 兼容接口（SSE 流式）
zzc-check probe \
  --endpoint https://relay.example.com/v1 \
  --protocol openai \
  --model gpt-4o-mini \
  --stream=true \
  --json

# Anthropic 兼容接口（SSE 流式）
zzc-check probe \
  --endpoint https://relay.example.com/v1 \
  --protocol anthropic \
  --model claude-3-5-sonnet-latest \
  --stream=true
```

### 标准归因字段（`attribution`）

| `attribution` | 含义 |
| --- | --- |
| `ok` | HTTP 2xx，流式正常收到结束标记（`[DONE]`+`finish_reason` 或 `message_stop`）且回显随机校验词 |
| `auth_error` | HTTP 401/403 或本地未设置凭证环境变量（需核对 Key、分组或地区权限） |
| `rate_limited` | HTTP 429（上游限流或额度耗尽） |
| `unsupported_param` | HTTP 400/404/422（模型别名或协议参数不受支持） |
| `upstream_5xx` | HTTP 5xx（上游网关或模型侧服务端故障） |
| `upstream_stream_error` | **HTTP 200 伪成功**：响应体或 SSE 事件内嵌 `error` 对象 |
| `incomplete_stream` | **流式截断**：HTTP 200 但连接中断或缺少正常结束标记 |
| `nonce_mismatch` | 响应已完成但未回显本次随机校验词（可能返回缓存/固定报错文本） |
| `invalid_response` | 非法 JSON / SSE 块格式异常 |
| `network_error` | DNS 解析失败、连接拒绝、超时或被默认 SSRF 防护拦截 |

## 许可证

MIT
