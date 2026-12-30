# ffos_modbus_slave 测试设计

更新日期：2026-12-25

## 分层与目录

测试分三层，各自有固定目录：

- 单元测试：`server/*_test.go`，按模块拆分，白盒验证函数级行为（Go `testing`，仅标准库）。
- 集成测试：`server/http_test.go`、`server/slave_test.go`、`server/master_test.go`，使用 `httptest`、`net.Pipe` 与临时 TCP 端口验证协议、API 与并发协作。
- 上板测试：真实 ffos 设备上安装 `.opkg`（amd64/arm64）后验证页面、TCP 从站/主站与串口（`/dev/ttyUSB*`）访问。

## 编写顺序

先写单元测试锁定函数行为，再补集成测试覆盖模块协作，最后按风险排定上板测试；每层先写失败用例，再写实现。

## 模块索引

用例文档按模块一份，放在 `用例/<模块>.md`；表格里的「用例文档」列填这个路径。

| 模块 | 用例文档 | 状态 |
| --- | --- | --- |
| modbus | [用例/modbus.md](用例/modbus.md) | 已通过 |

新增模块时按下面的写法补一行：

```text
| <模块名> | [用例/<模块>.md](用例/<模块>.md) | <未开始 / 编写中 / 已通过> |
```

## 通过准则

- 单元与集成测试：`make test`（`CGO_ENABLED=0 go test ./...`）全部通过；涉及并发的数据表与引擎需额外运行 `go test -race ./...`（环境支持时纳入）。
- 静态检查：`gofmt -l server` 无输出、`go vet ./...` 通过。
- 构建与打包：`make build`、`make pack`、`make build-linux-amd64`、`make build-linux-arm64`、`make pack-linux-amd64`、`make pack-linux-arm64` 全部通过。
- 文档自检：`python3 tools/doc_kit/doc_lint.py` 与 `python3 tools/doc_kit/doc_symbols.py` 无 error。
- 出现失败时先确认是否预期失败并记录原因，不跳过断言。

## 执行入口

统一入口为 `make test`；另有：

- `make build` / `make pack`：本机构建与打包
- `make build-linux-amd64` / `make build-linux-arm64`：双架构隔离构建
- `make pack-linux-amd64` / `make pack-linux-arm64`：双架构打包
- `ffos-app dev . --listen 127.0.0.1:18090`：本地联调页面与 API

执行结果与失败日志记录到 `docs/开发文档/测试记录/` 下的对应文档。
