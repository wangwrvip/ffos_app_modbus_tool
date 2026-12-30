# modbus 测试用例

| 属性 | 值 |
| --- | --- |
| 模块 | 详细设计/modbus/README.md |
| 关联设计 | 详细设计/modbus/README.md |
| 更新日期 | 2026-12-28 |

## 用例清单

| 编号 | 关联需求 | 前置条件 | 步骤 | 预期 | 自动化 |
| --- | --- | --- | --- | --- | --- |
| TC-MODBUS-001 | REQ-001 | 无 | 1. 构造功能码 01/02 读请求 PDU 并解析 2. 构造响应 | 请求字段与响应位打包正确 | `server/pdu_test.go` |
| TC-MODBUS-002 | REQ-001 | 无 | 1. 构造功能码 03/04 读请求 2. 构造响应 | 字节数 = 寄存器数×2，寄存器值正确 | `server/pdu_test.go` |
| TC-MODBUS-003 | REQ-001 | 无 | 1. 构造 05/06/0F/10 写请求并解析 | 写值、数量、字节数与回显正确 | `server/pdu_test.go` |
| TC-MODBUS-004 | REQ-001 | 无 | 1. 请求数量/地址越界 2. 功能码不支持 | 分别返回异常码 03/02/01 | `server/pdu_test.go` |
| TC-MODBUS-005 | REQ-001 | 无 | 1. 计算标准向量 CRC16 与 LRC | CRC16 低字节在前、LRC 取反加一正确 | `server/crc_test.go`、`server/lrc_test.go` |
| TC-MODBUS-006 | REQ-001 | 空数据表 | 1. 读/写四区数据表 2. 越界访问 | 合法访问生效；越界返回错误 | `server/datastore_test.go` |
| TC-MODBUS-007 | REQ-001 | 临时目录 | 1. 保存配置 2. 重新读取 | 字段往返一致，文件权限 0600，非法值拒绝 | `server/config_test.go` |
| TC-MODBUS-008 | REQ-001 | 临时 TCP 端口 | 1. 启动从站 TCP 2. 主站发 01~10 读/写 | 响应正确且写入反映到数据表 | `server/slave_test.go` |
| TC-MODBUS-009 | REQ-001 | 模拟对端 | 1. 主站读/写 2. 对端返回异常码 3. 超时/断开 | 正常解析；异常码原样上报；超时/断连有状态与日志 | `server/master_test.go` |
| TC-MODBUS-010 | REQ-001 | `net.Pipe` | 1. 构造 RTU 帧、ASCII 帧 2. 坏 CRC/LRC 帧 3. 粘包拆包 | 正确分帧、坏帧丢弃并记录 | `server/transport_test.go` |
| TC-MODBUS-011 | REQ-001 | 无串口设备 | 1. 构造非法串口参数 2. 打开不存在设备 | 参数校验报错；打开失败返回明确错误 | `server/serial_test.go` |
| TC-MODBUS-012 | REQ-001 | `httptest` | 1. 依次请求配置/数据表/从站/主站/日志 API 2. 发送非法参数与错误方法 | 成功返回 JSON；错误返回统一错误信封与对应状态码 | `server/http_test.go` |
| TC-MODBUS-013 | REQ-001 | 构建环境 | 1. `make test`、`gofmt`、`go vet` 2. `make pack` 并 `tar -tzf` | 全部通过；包内仅运行时白名单 | 命令执行记录 |
| TC-MODBUS-014 | REQ-001 | 构建环境 | 1. `make build-linux-amd64/arm64` 2. `make pack-linux-amd64/arm64` 3. `file` 与 `tar -tzf` | 两架构 ELF 架构正确、`.opkg` 互不覆盖本机产物 | 命令执行记录 |
| TC-MODBUS-015 | REQ-001 | `ffos-app dev` | 1. 本地启动页面 2. 配置模式/参数、编辑数据表、查看日志 | 页面在子路径下工作，资源/API 使用相对路径 | 手工验证 |
| TC-MODBUS-016 | REQ-001 AC-9 | `ffos-app dev` + 无头浏览器 | 1. 从站+TCP 检查 `data-show` 可见性 2. 切换 RTU/ASCII/主站+TCP | 仅对应模式/传输的字段可见（TCP 显示监听项、RTU/ASCII 显示串口项、主站显示远端项） | `ui/app_test.mjs` + 无头浏览器冒烟 |
| TC-MODBUS-017 | REQ-001 AC-10 | 两个从站定义 | 1. 启动多从站 TCP 2. 分别以 Unit ID 1/2 读各自数据表 | 各 ID 返回各自数据表内容，互不串数据 | `server/multislave_test.go` |
| TC-MODBUS-018 | REQ-001 AC-11 | 从站定义 + IgnoreUnitID | 1. 未定义 Unit ID 请求 2. 开启 IgnoreUnitID 后任意 ID 请求 | 未定义 ID 被忽略；IgnoreUnitID 时按默认从站响应 | `server/multislave_test.go` |
| TC-MODBUS-019 | REQ-001 AC-12 | 多从站配置 | 1. `GET/PUT api/datastore?unit=N` 2. `POST api/datastore/clear` 带 unit 3. 旧单表文件 | 按 unit 读写/清空互不影响；旧 `datastore.json` 归入默认从站；未知 unit 返回 400 | `server/multislave_http_test.go`、`server/datastore_store_test.go` |
| TC-MODBUS-020 | REQ-001 AC-10/AC-12 | 临时配置目录 | 1. 多从站数据表写盘 `datastores.json` 2. 重启应用读取 | 数据表恢复；容量变化重建保留未变 ID 数据；文件权限 0600 | `server/datastore_store_test.go`、`server/multislave_config_test.go` |

## 维护规则

- 每个模块一份，TC 编号在本文件内递增；跨模块用例放主模块并注明。
- 关联需求写 `REQ-xxx`；纯重构 / 杂务写 `—`。
- 「自动化」写具体测试文件与用例名，便于在用例执行记录里回填结果。
