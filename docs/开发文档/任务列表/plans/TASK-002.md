# TASK-002：配置表单按模式/传输动态显示 + 多从站 ID 独立数据表

更新日期：2026-12-28
状态：已完成（2026-12-28）

## 目标

对齐 Modbus Slave（Witte Software）的多从站模型与配置界面：

1. **配置表单按模式/传输动态显示**：当前 `ui/index.html` 把 TCP 与串口的全部字段固定显示；改为按「角色（从站/主站）+ 传输方式（TCP / RTU 串口 / RTU over TCP / ASCII）」动态显示对应字段，隐藏无关字段（如 TCP 模式隐藏串口设备/波特率/校验/停止位；RTU/ASCII 隐藏 TCP 端口项；RTU over TCP 用 TCP 远端项）。
2. **多从站 ID 独立四区数据表**：参考 Modbus Slave（一个连接 + 多个从站窗口，按报文 Unit ID 区分数据），同一 TCP 监听/串口/RTU over TCP 连接按报文 Unit ID 分发到各从站 ID 自己的四区数据表；从站定义列表可增删改（Unit ID、各数据表容量/起始地址范围），持久化；TCP 可选「忽略 Unit ID」（Modbus Slave 的 Ignore Unit ID 选项：所有 ID 共用默认从站数据表）。

## 已确认决策

| 日期 | 决策 | 依据 |
| --- | --- | --- |
| 2026-12-28 | 多从站模型：每 ID 独立四区数据表，同一连接按 Unit ID 分发 | 用户任务登记选择（参考 Modbus Slave） |
| 2026-12-28 | 前端：从站列表 + 选中查看（数据表区域随选中从站切换） | 用户任务登记选择 |
| 2026-12-28 | 任务档位：native（REQ 更新 + 设计更新 + 审核） | 用户任务登记选择 |
| 2026-12-28 | 调研依据：Modbus Slave 官方用户手册（modbustools.com/mbslave-user-manual.html）——每窗口独立数据、连接全局共享、Unit ID 区分、Ignore Unit ID 选项 | 2026-12-28 联网调研 |

## 范围

- 包含：
  - 后端 `Config` 新增从站定义 `Slaves []SlaveDef`（UnitID、各数据表容量）；保留 `UnitID` 作为主站目标/默认从站 ID；`IgnoreUnitID` 选项（TCP）。
  - 后端数据表管理：按 Unit ID 的 `Datastore` 映射（`map[byte]*Datastore`），API 按 `unit` 参数读写；持久化到 `datastores.json`（兼容旧 `datastore.json`：旧文件归入默认从站）。
  - 从站引擎：按报文 Unit ID 查对应从站定义 → 查该 ID 的 `Datastore`；无对应定义时忽略（串行语义）或按 IgnoreUnitID 走默认；支持「未定义 ID」的异常响应策略（默认忽略，可配）。
  - 从站定义 CRUD API：`GET/PUT/POST/DELETE api/slaves`（或合并到 `api/config` 的 `slaves` 字段 + 专用 CRUD）。以 `api/config` 内 `slaves` 字段 + `api/slaves` 精简接口为准。
  - 数据表 API 增加 `unit` 参数（缺省默认从站）：`GET api/datastore?unit=N`、`PUT api/datastore/cell`（`unit` 字段）、`POST api/datastore/clear`（`unit` 字段）。
  - 前端：从站列表（显示 ID/容量/状态，可添加/删除）；选中从站后数据表区域显示其四区；配置表单按模式/传输动态显示；Ignore Unit ID 选项。
  - 测试、设计/REQ/用例/测试记录同步更新。
- 不包含：UDP 传输、Modbus Slave 的显示格式/图表/Workspace/OLE 自动化、从站定义地址范围之外的显示格式。

## 实施步骤

### M1 配置与数据结构

- `server/config.go`：新增 `SlaveDef`（`UnitID byte`、`Datastore DatastoreConfig`）；`Config.Slaves []SlaveDef`；`Config.IgnoreUnitID bool`；校验：`Slaves` 非空、UnitID 唯一且 1..247、每项容量 1..65536；`UnitID` 仍校验。默认配置 `Slaves: [{UnitID: 1, ...默认容量}]`。
- `server/slave.go`：`Slave` 改持有 `slaves map[byte]*Datastore` 与 `slaveDefs []SlaveDef`，按 `unitID` 路由；`execute(req, ds)` 改为按目标数据表执行；新增 `slave.setDatastores`/`Lookup`；无匹配 ID 的响应策略（默认忽略）。
- 测试：config 新字段校验、default、圆整；slave 按 ID 分发到各自 Datastore、未定义 ID 忽略、IgnoreUnitID 共用默认。

### M2 多数据表管理与持久化

- `server/datastore.go`：`DatastoreStore`（`map[byte]*Datastore` + 容量映射），`NewDatastoreStore(defs)`、`Get(unit)`、`Snapshot(unit)`、`Import(unit, snap)`、`Persist`/`Load`（`datastores.json`，兼容旧 `datastore.json`）。
- `server/app.go`：App 改持 `DatastoreStore`；`persistDatastoreQuiet` 保存全部从站数据表；配置保存时按 `Slaves` 增删重建数据表（保留未变 ID 的内容）。
- 测试：多 ID 独立数据、重启恢复、旧单表文件兼容。

### M3 API 与从站引擎

- `api/datastore*` 增加 `unit` 参数（GET 查询参数 / PUT、POST 请求体字段），缺省为默认从站（`Slaves[0].UnitID` 或 `cfg.UnitID`）。
- `api/slaves` 与 `api/config` 的 `slaves` 字段：保存后按 §M2 重建。
- 从站状态返回 `units`（各 ID 请求计数或总计数）。
- 测试：HTTP API 多 unit 读写与清空、从站多 ID 响应各自数据、启停保留。

### M4 前端动态表单与从站列表

- `ui/index.html`：配置区按 `data-show-for` 分组（mode=slave/master、transport=tcp/rtu/rtu_over_tcp/ascii）；新增从站列表区；数据表区显示当前选中从站。
- `ui/app.js`：`updateFormVisibility()` 按 select 值切换 `.hidden`；`renderSlaves()` 列从站、添加/删除、选中切换；数据表 API 带 `unit`；配置保存时带上 `slaves` 与 `ignoreUnitId`。
- `ui/styles.css`：`.hidden { display:none }`、从站列表样式。
- 验证：`node --check ui/app.js`；`ffos-app dev` 手工/curl 冒烟。

### M5 文档、测试与交付

- 同步 `REQ-001`（更新 AC 或新增 REQ-002？按 native 更新 REQ-001 AC 并补变更记录）、`详细设计/modbus/README.md`、用例（`用例/modbus.md` 新增 TC）、测试记录、`README.md`、`CLAUDE.md`、`doc_symbols.json`。
- `make test`、`go test -race`、`gofmt`、`go vet`、`make build`、`make pack`、`make build-linux-{amd64,arm64}`、`make pack-linux-{amd64,arm64}`、`ffos-app validate`、`doc_lint`、`doc_symbols`。

## 验收映射

| 验收项 | 对应里程碑 | 验证方式 |
| --- | --- | --- |
| AC-9 配置表单按模式/传输动态显示 | M4 | 静态检查 + `ffos-app dev` 冒烟 |
| AC-10 多从站 ID 各自四区数据表并持久化 | M1–M3 | `slave_test.go`、`datastore_test.go`、`config_test.go`、`http_test.go` |
| AC-11 同一连接按 Unit ID 分发；IgnoreUnitID | M1、M3 | `slave_test.go` |
| AC-12 从站列表增删改与 API | M2、M3、M4 | `http_test.go` + 冒烟 |

## 风险与关注点

- 旧配置/旧数据表兼容：`config.json` 无 `slaves` 字段时按默认从站（`UnitID`）初始化；旧 `datastore.json` 归入默认从站。
- 数据表持久化格式从单份改为多份 `datastores.json`，需迁移逻辑与测试。
- 前端表单隐藏后仍保留字段值，避免切换传输时丢配置；保存时后端校验按 `Slaves` 而非旧单表。
- 从站 Unit ID 0 的 Modbus 广播语义：参考官方「0 也接受用于直连 Modbus TCP」；本实现可允许 0 作为从站（与 1..247 并列），但主站 UnitID 校验仍 1..247（或放宽，需一致）。
- 多从站容量：`Slaves` 数量上限（如 64）防止资源滥用。
