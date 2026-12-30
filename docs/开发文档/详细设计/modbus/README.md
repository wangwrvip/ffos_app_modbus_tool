# modbus 模块详细设计

更新日期：2026-12-28

## 模块概述

本模块是 ffos 独立服务应用 `com.ffos.modbustool`（显示名「Modbus 调试工具」）的完整实现：Go 标准库后端（`server/`）与原生静态前端（`ui/`），打包为 `.opkg`，以服务应用运行在 ffos 中。后端提供 Modbus TCP/RTU/ASCII 三种传输模式的从站模拟器与主站调试能力，前端提供模式/参数配置、四区数据表编辑、主站读写面板与通讯日志查看。

## 职责与边界

负责：

- 应用清单：`manifest.json` 为 `schemaVersion: 2`、`id: com.ffos.modbustool`、`name: Modbus 调试工具`、`permissions: ["root"]`、`service.command: ["bin/server"]`、`upstream.kind: unix`。
- 协议编解码：功能码 01/02/03/04/05/06/0F/10 的请求/响应 PDU 解析与构造、MBAP 头、CRC16、LRC、异常响应（异常码 01~04）。
- 从站：监听 TCP（仅回环地址）或串口/RTU over TCP，按报文 Unit ID 分发到各从站 ID 独立的四区数据表（多从站，参考 Modbus Slave 模型）；从站定义列表可增删改；TCP 支持 Ignore Unit ID；请求日志。
- 主站：连接 TCP/RTU over TCP/串口，单次读写与周期轮询，超时/断连/异常响应处理。
- 持久化：配置保存到 `FFOS_APP_CONFIG_DIR/config.json`（0600）；各从站四区数据表保存到同目录 `datastores.json`（0600，兼容旧单表 `datastore.json` 归入默认从站；API 写入、从站写请求与启动清空后落盘，重启恢复）；日志为内存环形缓冲（1000 条）。
- 双架构构建：`build-linux-amd64` / `build-linux-arm64` 隔离构建并分别打包。
- 前端页面：相对路径资源与 API，适配 ffos `/apps/<id>/` 子路径；配置表单按角色/传输方式动态显示对应字段；从站列表 + 选中查看数据表。

不负责：多设备批量管理、脚本化压测、网关/路由转发、云端同步、第三方 Modbus 库、TLS/加密传输、应用内登录鉴权（复用 ffos 网关注入身份头）。

## 接口定义

### 1. HTTP API（`server/app.go`）

所有接口使用相对前缀（页面请求 `api/...`）。错误统一返回 `{"error":{"code":"...","message":"..."}}`。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `api/config` | 读取当前配置（模式、TCP、串口、数据表容量、自动清零策略） |
| PUT | `api/config` | 保存配置到 `config.json`（校验后原子写入 0600） |
| POST | `api/slave/start` | 按当前配置启动从站（TCP 监听或串口监听），成功返回状态 |
| POST | `api/slave/stop` | 停止从站并关闭连接 |
| GET | `api/slave/status` | 从站运行状态、监听地址、已处理请求数、最近错误 |
| GET | `api/datastore?unit=N` | 读取指定从站（缺省默认从站）的四区数据表快照 |
| PUT | `api/datastore/cell` | 写入指定从站（`unit` 字段，缺省默认从站）的四区单元（区、起始地址、值数组） |
| POST | `api/datastore/clear` | 清空指定从站（`unit` 字段）的指定区或全部区 |
| GET/PUT | `api/config` 的 `slaves` / `ignoreUnitId` | 从站定义列表（UnitID、数据表容量）与 TCP Ignore Unit ID 选项 |
| POST | `api/master/read` | 主站发起一次读请求（功能码 01/02/03/04，单元 ID、起始地址、数量） |
| POST | `api/master/write` | 主站发起一次写请求（功能码 05/06/0F/10） |
| POST | `api/master/poll/start` / `stop` | 启动/停止周期轮询（间隔可配） |
| GET | `api/master/status` | 主站连接/轮询状态与最近响应 |
| GET | `api/logs` | 读取通讯日志（最近 N 条，可按方向/单元过滤） |
| DELETE | `api/logs` | 清空通讯日志 |

接口签名按「签名 / 参数 / 返回 / 错误码」书写见各实现文件注释；模块对外契约以本表为总览。

### 2. 协议编解码（`server/pdu.go`、`server/crc.go`、`server/lrc.go`）

```text
PDU 结构：功能码(1B) + 数据(nB)
  - 01 Read Coils / 02 Read Discrete Inputs：请求 addr(2B)+qty(2B)，响应 byteCount(1B)+bits
  - 03 Read Holding Registers / 04 Read Input Registers：请求 addr+qty，响应 byteCount+regs
  - 05 Write Single Coil：请求 addr+value(FF00/0000)，响应回显
  - 06 Write Single Register：请求 addr+value，响应回显
  - 0F Write Multiple Coils：请求 addr+qty+byteCount+bits，响应 addr+qty
  - 10 Write Multiple Registers：请求 addr+qty+byteCount+regs，响应 addr+qty
异常响应：功能码 | 0x80 + 异常码（01 非法功能 / 02 非法数据地址 / 03 非法数据值 / 04 从站设备故障）
```

- `CRC16Modbus(data []byte) uint16`：多项式 0xA001，初值 0xFFFF，低字节在前。
- `LRC(data []byte) byte`：求和取反加一。
- 数量限制：01/02 每次最多 2000 位，03/04 每次最多 125 个寄存器，0F 最多 1968 位，10 最多 123 个寄存器；越界返回异常码 03；地址越界返回异常码 02。

### 3. 配置与数据表（`server/config.go`、`server/datastore.go`）

```text
Config {
  Mode          string   // "slave" | "master"
  Transport     string   // "tcp" | "rtu" | "rtu_over_tcp" | "ascii"
  TCP           TCPConfig { ListenAddr string; Port int; RemoteAddr string; RemotePort int }
  Serial        SerialConfig { Device string; Baud int; DataBits int; Parity string; StopBits int }
  UnitID        byte     // 主站目标单元 ID / 默认从站 ID
  Slaves        []SlaveDef // 从站定义列表（最多少量上限，如 16~64）；每项 UnitID + DatastoreConfig
  IgnoreUnitID  bool     // TCP 下忽略 Unit ID，所有 ID 共用默认从站数据表（Modbus Slave Ignore Unit ID）
  Datastore     DatastoreConfig // 兼容字段：Slaves 为空时作为默认从站的容量配置
  Poll          PollConfig { Enabled bool; IntervalMs int }
}
SlaveDef { UnitID byte; Datastore DatastoreConfig }
```

- 持久化：`FFOS_APP_CONFIG_DIR/config.json`，权限 0600，原子替换写入；各从站数据表持久化到同目录 `datastores.json`（0600，键为 Unit ID；旧 `datastore.json` 兼容归入默认从站；`clearOnStart` 为 true 时启动不恢复并清空）；未设置 `FFOS_APP_CONFIG_DIR` 时回退到 `./.ffos-dev/config/config.json`。
- 数据表：每从站 ID 一份四区数据表（`map[byte]*Datastore`）；四区序号寻址（0 起），线圈/离散输入为位，保持/输入寄存器为 16 位无符号；默认固定容量，越界返回错误；容量在配置保存时按 `Slaves` 重建（保留未变 ID 的数据）。
- 从站定义：`Slaves` 非空、UnitID 唯一（1..247，参考 Modbus Slave 允许 0 表示直连源）；每项容量 1..65536；数量上限（如 64）。`Slaves` 为空时兼容旧配置：按 `UnitID` + `Datastore` 生成单个默认从站。
- 自动清零：主站写入后保留（默认）；`ClearOnStart` 为 true 时进程启动或从站启动时清空数据表。

### 4. 传输层（`server/transport.go`、`server/serial.go`）

- TCP 从站：`net.Listen("tcp", "127.0.0.1:<port>")`，拒绝绑定非回环地址；每连接 goroutine 读取 MBAP 帧。
- TCP 主站：`net.DialTimeout("tcp", "<remote>:<port>", timeout)`。
- RTU：串口（`syscall.Termios` 配置波特率/数据位/校验/停止位，`VMIN=0, VTIME` 超时）；帧 = 地址(1B)+PDU+CRC(2B)；帧间隔≥3.5 字符时间或超时后分帧。
- RTU over TCP：与 RTU 相同帧格式，走 TCP 字节流。
- ASCII：帧 = `:` + 地址(1B)+PDU+LRC(1B) + CRLF，全部字节 ASCII 十六进制表示。
- 串口仅支持 Linux（`//go:build linux`）；非 Linux 平台编译返回「串口仅支持 Linux」错误。波特率支持 1200/2400/4800/9600/19200/38400/57600/115200。

### 5. 双架构构建与打包（`Makefile`、`scripts/pack-arch.sh`）

- `build`：本机构建到 `bin/server`（供 `ffos-app dev .`）。
- `build-linux-amd64` / `build-linux-arm64`：`CGO_ENABLED=0 GOOS=linux GOARCH=<arch> go build -trimpath -o build/linux-<arch>/server ./server`，不覆盖 `bin/`。
- `pack-linux-amd64` / `pack-linux-arm64`：`scripts/pack-arch.sh <arch> dist/com.ffos.modbustool-linux-<arch>.opkg`，仅暂存运行时白名单（`manifest.json`、`icon.svg`、`ui/`、`app-key.json`（存在时）、`bin/server`）后调用 `scripts/pack-app.sh`。
- `pack`：本机构建后打包 `dist/com.ffos.modbustool.opkg`。

## 数据结构

- `Config`：见上节，字段全部可 JSON 序列化，持久化。
- `Datastore`：`Coils []bool`、`DiscreteInputs []bool`、`HoldingRegisters []uint16`、`InputRegisters []uint16`，并发访问带 `sync.RWMutex`。
- `DatastoreStore`：`map[byte]*Datastore` + `SlaveDef` 列表；`Get(unit)` 取对应数据表；`Snapshots()` / `Import(unit, snap)` / `Save`·`Load`（`datastores.json`）。
- `LogEntry`：`{Time time.Time, Direction string, Transport string, UnitID byte, Function int, Summary string, Raw []byte}`，环形缓冲最多 1000 条。
- `SlaveStatus` / `MasterStatus`：运行状态、连接数、请求/错误计数、最近错误与响应；`SlaveStatus.Units` 列出已定义的从站 ID 与各自处理计数。

## 流程

1. **启动**：读取并校验配置（不存在则用默认值）→ 初始化数据表与日志 → 注册 HTTP 路由 → 监听 `FFOS_APP_SOCKET` 或 `127.0.0.1:$FFOS_APP_PORT`（默认 18090）→ 主站周期轮询由页面通过 `POST api/master/poll/start` 控制（启动时不自动轮询，避免无目标设备时刷错误日志）。
2. **从站启动**：页面提交 `POST api/slave/start` → 按 Transport 打开 TCP 监听或串口 → 按连接读取帧 → 解析地址/单元 ID → 查从站定义并取该 ID 的数据表 → 功能码分发到对应数据表 → 构造响应并写回；坏帧/校验失败丢弃并记录日志；未定义的 Unit ID 忽略（串行语义），IgnoreUnitID 为 true 时按默认从站处理。
3. **主站请求**：页面提交 `POST api/master/read|write` → 按配置建立连接（或复用）→ 发送请求帧 → 等待超时响应 → 校验 CRC/LRC 与事务 ID → 解析响应或异常码 → 返回数据与状态；失败记录日志并保留连接状态。
4. **周期轮询**：`POST api/master/poll/start` 按间隔重复读请求；`stop` 后停止并释放定时器；单轮失败不中止轮询，连续失败计数展示。
5. **配置保存**：`PUT api/config` → 校验字段范围 → 原子写入 `config.json`（0600）→ 若从站/主站运行中则提示需重启生效（不自动断开现有连接）。
6. **异常恢复**：监听/串口打开失败返回明确错误并记录；主站超时/断连设置状态并允许重试；进程收到信号退出时关闭连接与监听。

## 依赖

- Go 1.22+ 标准库（`net`、`encoding/binary`、`syscall`、`sync`、`time`、`encoding/json`、`net/http`）。
- 串口依赖 Linux `termios`（通过 `syscall.Termios` + `syscall.Syscall6(syscall.SYS_IOCTL, ...)`，无需 cgo）；仅 Linux 可用。
- 前端为原生 HTML/CSS/JS，不引用 CDN；ffos Host Bridge 消息沿用 `v: 1`。

## 测试要点

- PDU 编解码：每个功能码正常请求/响应、异常码 01~04、数量与地址边界（2000/125/1968/123）。
- CRC16/LRC：标准向量与坏帧校验。
- 数据表：四区读写、越界、清空、容量、并发安全（`-race`）。
- 配置：默认值、往返持久化、0600 权限、非法值拒绝、原子写入。
- 从站/主站：TCP 模拟对端覆盖 01~10 正常与异常、超时、断连；多从站按 Unit ID 分发到各自数据表、未定义 ID 忽略、IgnoreUnitID 共用默认；RTU over TCP 与 ASCII 帧分帧/粘包/CRC 失败。
- 串口：参数校验与错误路径（无真实硬件时验证构造与报错）。
- HTTP API：各接口正常/错误返回、错误信封格式、数据表修改后从站响应反映新值。

## 修改日志

| 日期 | 版本 | 说明 |
| --- | --- | --- |
| 2026-12-25 | 0.1.0 | 新建模块详细设计（TASK-001 需求登记阶段） |
| 2026-12-26 | 0.1.0 | TASK-001 实施完成：同步 API 实现文件为 server/app.go，明确数据表为内存数据（配置持久化） |
| 2026-12-28 | 0.1.0 | TASK-002：补充多从站 ID 独立数据表、从站定义（Slaves/IgnoreUnitID）与前端动态表单设计（参考 Modbus Slave 官方手册） |
