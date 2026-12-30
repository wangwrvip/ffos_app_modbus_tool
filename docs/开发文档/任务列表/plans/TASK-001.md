# TASK-001：ffos Modbus 调试工具应用实施计划

更新日期：2026-12-25
状态：已完成（2026-12-26）

## 目标

把 ffos 独立应用模板改造成 `com.ffos.modbustool`（显示名「Modbus 调试工具」）：Go 标准库后端 + 原生静态前端，支持 Modbus TCP/RTU/ASCII 全模式与从站/主站双角色，配置与四区数据表持久化，并提供 amd64/arm64 双架构交叉构建与打包。

## 已确认决策

| 日期 | 决策 | 依据 |
| --- | --- | --- |
| 2026-12-25 | 任务档位：`full` | 用户任务登记选择 |
| 2026-12-25 | 范围：TCP + RTU 串口 + ASCII 全模式 | 用户任务登记选择 |
| 2026-12-25 | 角色：从站模拟器 + 主站读写调试 | 用户任务登记选择 |
| 2026-12-25 | 前端技术栈：纯静态 HTML/JS（无 Node 构建依赖） | 用户任务登记选择 |
| 2026-12-25 | 串口权限：manifest 声明 `schemaVersion: 2` + `permissions: ["root"]` | 用户任务登记选择（ffos 无串口权限） |
| 2026-12-25 | 持久化：配置与四区数据表写入 `FFOS_APP_CONFIG_DIR/config.json`（0600）；日志放内存 | 用户任务登记选择 |
| 2026-12-25 | 应用显示名：`Modbus 调试工具` | 用户任务登记选择 |
| 2026-12-25 | 依赖：仅 Go 标准库（串口用 `syscall.Termios` + `ioctl`，不引第三方库） | 项目模板约束与双架构静态编译需要 |
| 2026-12-25 | 多架构打包：仿 `ffos_frpc`/`ffos_tailscale`，`build/linux-<arch>/` 隔离构建，`scripts/pack-arch.sh` 出包 | 仓库先例与项目约定 |

## 范围

- 包含：`REQ-001` 列出的全部包含项。
- 不包含：多设备管理、脚本化/循环深度压测、网关/路由转发、云端同步、第三方 Modbus 库、TLS。

## 实施步骤

### M1 应用标识与多架构构建

- 改造 `manifest.json`：`schemaVersion: 2`、`id: com.ffos.modbustool`、`name: Modbus 调试工具`、`description`、`permissions: ["root"]`；`icon.svg` 与 UI 标题同步。
- 改造 `go.mod` 模块路径；`Makefile` 增加 `build-linux-amd64`、`build-linux-arm64`、`pack-linux-amd64`、`pack-linux-arm64`（依赖 `scripts/pack-arch.sh`，仅暂存白名单运行时文件）。
- 写 `scripts/pack-arch.sh` 并验证 `bash -n`。

### M2 Modbus 编解码与 PDU 处理

- 实现 `server/pdu.go`：功能码常量、请求/响应 PDU 解析与构造（01/02/03/04/05/06/0F/10）、地址与数量校验、位打包/解包、异常响应构造。
- 实现 `server/crc.go`：CRC16/MODBUS 计算与校验；`server/lrc.go`：LRC 计算与校验。
- 编写 `server/pdu_test.go`、`server/crc_test.go`、`server/lrc_test.go`。

### M3 从站数据表与配置存储

- 实现 `server/datastore.go`：四区数据表（Coils/DiscreteInputs/Holding/Input，容量配置与边界校验）、读写访问、按从站 ID 的可选内存隔离、自动清零策略。
- 实现 `server/config.go`：配置结构、默认值、校验、持久化（原子写入 `0600`）、脱敏/恢复。
- 编写 `server/datastore_test.go`、`server/config_test.go`。

### M4 传输层（TCP/RTU/ASCII 与串口）

- 实现 `server/serial.go`：基于 `syscall.Termios` 打开/关闭/配置串口（波特率 1200~115200、数据位、校验、停止位）、带超时读写；`//go:build linux`，非 Linux 平台返回明确错误。
- 实现 `server/transport.go`：TCP 服务端/客户端、RTU over TCP、ASCII 帧封装（`:` 起始 + CRLF 结尾 + LRC）、MBAP 头（事务 ID、协议 ID、长度、单元 ID）编解码、分帧读取（超时/粘包处理）。
- 编写 `server/serial_test.go`（仅参数/构造校验，无真实串口）、`server/transport_test.go`（使用 `net.Pipe` 与临时 TCP 端口）。

### M5 从站与主站引擎

- 实现 `server/slave.go`：从站监听（TCP/RTU over TCP 服务端/串口）、按单元 ID 路由、功能码分发到数据表、异常码响应、请求日志环形缓冲。
- 实现 `server/master.go`：主站连接与单次请求（TCP/RTU over TCP/串口）、超时重试与断连状态、响应解析与异常码返回、周期轮询（可启停）。
- 编写 `server/slave_test.go`、`server/master_test.go`（模拟对端，覆盖正常/异常/超时/断连）。

### M6 HTTP API 与前端页面

- 实现 `server/app.go`、`server/http.go`：复用 `main.go` 的 handler 结构；新增 API：
  - `GET/PUT /api/config`：读取/保存连接与数据表配置；
  - `POST /api/slave/start`、`POST /api/slave/stop`、`GET /api/slave/status`；
  - `GET /api/datastore`、`PUT /api/datastore/cell`（按区/地址/值写入）；
  - `POST /api/master/read`、`POST /api/master/write`、`GET /api/master/status`；
  - `GET /api/logs`、`DELETE /api/logs`。
- 重写 `ui/index.html`、`ui/app.js`（可加 `ui/styles.css`）：模式/连接参数表单、从站数据表编辑（四个区 Tab）+ 地址/值批量编辑、主站读/写操作面板与轮询开关、通讯日志面板；全部使用相对路径，Host Bridge 消息沿用 `ffos:window.setTitle`/`ffos:notify`。
- 编写 `server/http_test.go`（`httptest` 覆盖全部 API 与错误路径）。

### M7 测试、检查与交付

- 单元与集成：`make test`（`CGO_ENABLED=0 go test ./...`）；若环境支持补 `go test -race ./...`。
- 静态检查：`gofmt -l server`、`go vet ./...`。
- 双架构构建与打包：`make build-linux-amd64`、`make build-linux-arm64`、`make pack-linux-amd64`、`make pack-linux-arm64`；`file`/`readelf` 核对产物架构；`tar -tzf` 检查两个 `.opkg` 的成员均为运行时白名单。
- 同步文档：`概要设计.md`、`详细设计/modbus/README.md`、测试设计/用例、测试记录与报告、`工具符号规则表`（`doc_symbols.json`）、`README.md`、`CLAUDE.md`；`python3 tools/doc_kit/doc_lint.py` 与 `doc_symbols.py` 通过。
- 收口：更新进度记忆，关闭任务（用户确认是否提交 git）。

## 验收映射

| 验收项 | 对应里程碑 | 验证方式 |
| --- | --- | --- |
| AC-1 应用标识与打包 | M1、M7 | `make pack`、`tar -tzf` |
| AC-2 构建/测试/静态检查/文档检查 | M2–M7 | `make test`、`gofmt`、`go vet`、`doc_lint`、`doc_symbols` |
| AC-3 从站 TCP 功能码 | M2、M3、M5 | `slave_test.go`、`http_test.go` |
| AC-4 主站 TCP 读写与异常 | M2、M5 | `master_test.go` |
| AC-5 RTU/ASCII 与串口 | M4、M5 | `transport_test.go`、`serial_test.go` |
| AC-6 数据表与配置持久化 | M3 | `datastore_test.go`、`config_test.go` |
| AC-7 页面与子路径 | M6 | 静态检查、`ffos-app dev` 手工验证 |
| AC-8 双架构构建与打包 | M1、M7 | `file`/`readelf`、`tar -tzf` |

## 风险与关注点

- 串口实现仅用标准库 `syscall`：需在 amd64/arm64 上都能编译（已验证 `syscall.Termios` 两架构常量一致）；不支持 Windows。
- 声明 `permissions: ["root"]`：ffos 安装时校验 `/dev/net/tun` 可访问（否则 409 `APP_ROOT_UNAVAILABLE`）；同目录 `ffos_tailscale` 已有先例。
- 从站监听只能绑定回环地址（`127.0.0.1`）或串口设备，不得绑定公网地址；页面暴露的串口路径与波特率需做范围校验，避免任意路径/参数注入。
- RTU/ASCII 帧解析需处理粘包、拆包、CRC 坏帧与超时；用 `net.Pipe` 与定时器覆盖。
- 子路径部署：所有前端资源与 API 请求必须相对路径（`./app.js`、`api/config`），不得以 `/` 开头。
- 前端无构建依赖：直接手写 HTML/CSS/JS，注意与 `scripts/pack-app.sh` 的白名单（`ui/` 目录整体打包）保持一致。
