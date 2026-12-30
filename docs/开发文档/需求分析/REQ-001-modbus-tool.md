# REQ-001：ffos Modbus 调试工具应用

| 属性 | 值 |
| --- | --- |
| 需求编号 | REQ-001 |
| 状态 | 已完成（待真机验收） |
| 涉及模块 | 详细设计/modbus/README.md；`server/`、`ui/`、`manifest.json`、`Makefile`、`scripts/` |
| 关联任务 | TASK-001 |

## 背景

本工程是 ffos 独立应用模板（`manifest.id` 原为 `com.example.app`），需要改造成 Modbus 调试工具应用 `com.ffos.modbustool`。参考常见的 Modbus Slave / Modbus Poll 工具：既能模拟从站维护四区数据表并响应主站读写，也能作为主站向从站设备发起读写调试。ffos 设备同时有 amd64 与 arm64 两种架构，应用需要能分别构建并打包对应架构的 `.opkg`。

## 目标

- 交付 ffos 独立服务应用 `com.ffos.modbustool`（显示名「Modbus 调试工具」）：Go 标准库后端 + 原生静态前端，打包为 `.opkg`。
- 支持 Modbus 三种传输模式：TCP（从站监听/主站连接）、RTU 串口（基于 `/dev/tty*`，含 RTU over TCP）、ASCII（串口/RTU over TCP 帧格式）。
- 从站模式：多从站 ID（同一连接按 Unit ID 分发，每个 ID 独立四区数据表）、四区数据表（线圈、离散输入、保持寄存器、输入寄存器）、可配置功能码、请求日志与事件计数。
- 主站模式：发起单次或周期轮询读写，解析响应，展示通讯日志。
- 配置与四区数据表持久化到 `FFOS_APP_CONFIG_DIR`（0600）；运行日志放内存环形缓冲。
- 考虑 amd64 与 arm64 双架构：隔离交叉构建并分别打包 `dist/com.ffos.modbustool-linux-amd64.opkg`、`dist/com.ffos.modbustool-linux-arm64.opkg`。
- 串口访问需要权限：manifest 声明 `schemaVersion: 2`、`permissions: ["root"]`，服务进程以 root 启动。

## 范围

- 包含：TCP/RTU/ASCII 三种传输模式（从站与主站）；功能码 01/02/03/04/05/06/0F/10；多从站 ID 独立数据表与从站列表管理；配置表单按模式/传输动态显示；从站数据表编辑与自动清零策略（可配置）；总线监视/通讯日志；配置与数据表持久化；am64/arm64 双架构交叉构建与打包；本地一键构建/测试/打包目标。
- 不包含：多设备管理、脚本化/循环深度压力测试、网关/路由转发、云端同步、第三方 Modbus 库（仅 Go 标准库与仓库无依赖约束）、TLS/串口调试助手等其他工具功能。

## 验收标准

| 编号 | 验收项 | 判定方式 |
| --- | --- | --- |
| AC-1 | `manifest.json` 为 `id=com.ffos.modbustool`、`name=Modbus 调试工具`、`schemaVersion: 2`、`permissions: ["root"]`；`make pack` 可打包，`tar -tzf` 仅含白名单运行时文件 | 命令执行与包内容检查 |
| AC-2 | `make build` / `make test` / `make pack` 通过；`gofmt`、`go vet ./...` 无问题；`doc_lint`/`doc_symbols` 通过 | 命令执行记录 |
| AC-3 | 从站 TCP 模式可监听可配置端口（仅本机回环地址），响应主站功能码 01/02/03/04/05/06/0F/10 正确；支持多从站 ID 过滤；数据表读写在页面与 API 可改 | 单元测试 + 集成测试 |
| AC-4 | 主站 TCP 模式可配置连接并执行单次/周期读写，正确解析正常与异常响应（异常码 01/02/03/04），超时与断连有明确状态与日志 | 单元测试 + 集成测试 |
| AC-5 | RTU 模式支持串口参数（设备路径、波特率、数据位、校验、停止位）与 RTU over TCP；ASCII 模式支持 LRC 与 `:`/CRLF 帧格式；串口打开失败返回明确错误 | 单元测试 |
| AC-6 | 四区数据表按主站写入更新并可持久化；重启后从 `config.json` 恢复；`config.json` 权限 0600 | 单元测试 + 文件检查 |
| AC-7 | 页面在 `/apps/<id>/` 子路径可用：相对路径资源与 API，无绝对 `/` 资源引用；可配置模式/参数、编辑四区数据表、查看通讯日志 | 静态检查 + `ffos-app dev` 手工验证 |
| AC-8 | 双架构隔离构建：`make build-linux-amd64` / `build-linux-arm64` 生成 `build/linux-<arch>/server`，`file` 核对架构；`pack-linux-amd64` / `pack-linux-arm64` 生成两个架构 `.opkg` 且互不覆盖本机 `bin/` | 命令执行与 `file` 检查 |
| AC-9 | 配置表单按模式与传输方式动态显示对应字段：TCP 不显示串口项，RTU/ASCII 不显示 TCP 监听/远端项，RTU over TCP 显示 TCP 远端项；切换时保留已填值 | 静态检查 + `ffos-app dev` 冒烟 |
| AC-10 | 多从站 ID 各自持有独立四区数据表：同一 TCP 监听/串口/RTU over TCP 连接按报文 Unit ID 分发到对应从站数据表；从站定义列表（Unit ID、数据表容量）可增删改并持久化；重启后各从站数据表恢复 | 单元测试 + 集成测试 + 冒烟 |
| AC-11 | TCP 支持「忽略 Unit ID」选项：开启后所有请求按默认从站处理；未定义 Unit ID 默认被忽略（串行语义） | 单元测试 |
| AC-12 | 数据表 API 支持按 `unit` 读写/清空（缺省默认从站）；从站状态返回各 ID 计数；旧单数据表文件兼容归入默认从站 | 单元测试 + HTTP 测试 |

## 变更记录

| 日期 | 变更内容 | 原因 |
| --- | --- | --- |
| 2026-12-25 | 新建需求卡 | 用户提出参考 modbus slave 功能实现 `com.ffos.modbustool`，支持 amd64 与 arm64 |
| 2026-12-28 | 新增 AC-9~AC-12：配置表单按模式/传输动态显示、多从站 ID 独立四区数据表（TASK-002） | 用户反馈配置项不随传输模式切换、RTU 只能开一个从站，要求参考 Modbus Slave 多从站实现 |
