<!-- doc-kit:claude begin -->
@AGENTS.md

> 上面一行把 `AGENTS.md` 的规则引进本文件；这个块由 doc-kit 维护，安装后不再改动。下面是这个项目自己的补充内容。
<!-- doc-kit:claude end -->

# ffos_modbus_slave

本文件只放这个项目的补充内容。通用规则在 `AGENTS.md`，不要在这里重复。

## 构建与测试速查

- `make build`：构建 `bin/server`（`CGO_ENABLED=0 go build -trimpath -o bin/server ./server`）
- `make test`：`CGO_ENABLED=0 go test ./...`
- `make pack`：打包 `.opkg`（先 `make build`，否则脚本拒绝占位 `bin/server`）
- `make clean`：清除 `bin` 与 `dist`
- 文档自检：`python3 tools/doc_kit/doc_lint.py`；符号校验：`python3 tools/doc_kit/doc_symbols.py`

## 架构速览

- `com.ffos.modbustool`（显示名「Modbus 调试工具」）：Go 1.22 标准库后端 + 原生静态前端（`ui/index.html`、`ui/app.js`、`ui/styles.css`），无第三方依赖、无 Node 构建。
- `server/main.go`：HTTP 服务入口；监听 `FFOS_APP_SOCKET`（Unix socket）或 `127.0.0.1:$FFOS_APP_PORT`（默认 `18090`）；挂载 `App.Handler` 与 `ui/` 静态资源。
- `server/app.go`：`App` 聚合配置、多从站数据表存储（`DatastoreStore`）、从站/主站引擎与日志；HTTP API 全部在 `Handler` 中注册（相对路径 `api/...`，数据表 API 支持 `unit` 参数）。
- `server/pdu.go` / `crc.go`：Modbus 功能码 01/02/03/04/05/06/0F/10 的 PDU 编解码、异常响应、CRC16、LRC。
- `server/datastore.go`：四区数据表（Coils/Discrete/Holding/Input），带锁访问；`DatastoreStore` 按从站 Unit ID 管理多份数据表并持久化到 `datastores.json`（兼容旧 `datastore.json`）。
- `server/config.go`：配置结构、默认值、校验与 `$FFOS_APP_CONFIG_DIR/config.json`（0600）原子读写。
- `server/transport.go` / `serial_linux.go` / `serial_other.go`：MBAP、RTU、ASCII 帧编解码与分帧；Linux 串口 termios（`//go:build linux`）。
- `server/slave.go` / `master.go`：从站（TCP/RTU/ASCII，多从站 ID 按 Unit ID 路由到各自数据表，IgnoreUnitID，写后持久化）与主站（单次读写、异常码、超时、轮询）。
- `server/logbuf.go`：通讯日志内存环形缓冲（1000 条）。
- `Makefile` + `scripts/pack-arch.sh`：本机构建/测试/打包与 amd64/arm64 隔离构建、分架构 `.opkg` 打包。

## 最容易违反的硬约束

- 服务只监听 `FFOS_APP_SOCKET` 或 `127.0.0.1:$FFOS_APP_PORT`（默认 18090），禁止绑定公网地址；从站 TCP 监听只允许回环地址。
- 前端资源与应用自身 API 请求必须使用相对路径（如 `./app.js`、`api/config`），禁止以 `/` 开头。
- 工作目录按应用安装目录对待，读取前端文件用相对路径；配置写 `FFOS_APP_CONFIG_DIR`（`config.json`/`datastores.json`），不得写程序目录。
- `bin/server` 仍是占位脚本或缺少 `ui/` 时打包脚本会拒绝打包，打包前必须先 `make build`。
- 不依赖 ffos 内部 Go 包；`go.mod` 只保留标准库（串口用 `syscall.Termios`，不引第三方库）。
- `manifest.json` 声明 `schemaVersion: 2` + `permissions: ["root"]`（串口访问需要）；平台私钥不得提交到仓库，`app-key.json` 由平台方签发后放置。
- 双架构产物不覆盖本机 `bin/`：用 `make build-linux-amd64/arm64` 与 `make pack-linux-amd64/arm64`。
