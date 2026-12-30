# ffos Modbus 调试工具（com.ffos.modbustool）

运行在 ffos 上的独立服务应用：既可作为 Modbus 从站模拟器维护四区数据表并响应主站读写，
也可作为主站向 Modbus 设备发起读写调试。支持 Modbus TCP、RTU 串口、RTU over TCP、ASCII
四种传输方式，以及 amd64/arm64 双架构构建与打包。

## 功能特性

- 从站模式：监听 TCP（仅回环地址）或串口/RTU over TCP，支持多从站 ID（`slaves` 列表，每项 Unit ID + 各自独立的四区数据表；同一连接按报文 Unit ID 分发到对应从站数据表，未定义 ID 忽略；TCP 可开启 `ignoreUnitId` 让所有请求按默认从站处理——参考 Modbus Slave 模型），支持功能码 01/02/03/04/05/06/0F/10，
  四区数据表（线圈、离散输入、保持寄存器、输入寄存器）可在页面与 API 编辑；页面从站列表可增删与切换查看。
- 主站模式：向 TCP/RTU over TCP/串口/ASCII 设备发送读写请求并解析响应；支持异常码、超时与断连处理，
  支持周期轮询（可启停）。
- 配置与四区数据表持久化：配置写入 `$FFOS_APP_CONFIG_DIR/config.json`（0600），
  各从站数据表写入 `$FFOS_APP_CONFIG_DIR/datastores.json`（0600，兼容旧单表 `datastore.json` 归入默认从站），重启后恢复。
- 前端为原生静态页面（`ui/index.html`、`ui/app.js`、`ui/logic.js`、`ui/styles.css`），配置表单按「模式 + 传输」联动显隐字段组（显示规则在 `ui/logic.js`，可用 `node --test ui/app_test.mjs` 测试）；无 Node 构建依赖，
  全部使用相对路径，适配 ffos `/apps/<id>/` 子路径与 Host Bridge。
- 串口访问需要权限：`manifest.json` 声明 `schemaVersion: 2` 与 `permissions: ["root"]`，
  服务进程以 root 启动（ffos 无串口权限；安装时校验 `/dev/net/tun` 可访问）。

## 目录结构

```text
.
├─ go.mod                  # 独立 Go module（仅标准库）
├─ manifest.json           # 应用清单 schemaVersion 2（permissions: ["root"]）
├─ icon.svg                # 桌面图标
├─ ui/                     # 原生前端页面（index.html / app.js / logic.js / styles.css）
├─ server/                 # Go 服务（HTTP API、协议编解码、数据表、从站/主站引擎、串口）
├─ Makefile                # build / test / pack / clean / 双架构构建与打包
├─ scripts/pack-app.sh     # 独立打包脚本（运行时白名单）
├─ scripts/pack-arch.sh    # 分架构暂存打包脚本（amd64/arm64）
└─ app-key.json            # 平台方签发后放入应用根目录（不预置）
```

## 构建与测试

```bash
make test             # go test ./...（若本机有 node 同时跑 ui/app_test.mjs）
node --test ui/app_test.mjs   # 单独跑前端纯逻辑测试
make build            # 生成本机 bin/server
make pack             # 生成 dist/com.ffos.modbustool.opkg（先 make build）
make build-linux-amd64   # 隔离交叉构建到 build/linux-amd64/server
make build-linux-arm64   # 隔离交叉构建到 build/linux-arm64/server
make pack-linux-amd64    # 生成 dist/com.ffos.modbustool-linux-amd64.opkg
make pack-linux-arm64    # 生成 dist/com.ffos.modbustool-linux-arm64.opkg
make clean               # 清理 bin/ dist/ build/
```

`bin/server` 初始是占位脚本，执行 `make build` 后会被真实二进制覆盖；
`pack` / `pack-linux-*` 会拒绝打包仍是占位脚本的工程。

## HTTP API（相对路径）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET/PUT | `api/config` | 读取 / 保存配置（模式、传输、TCP、串口、`slaves` 从站定义、`ignoreUnitId`、数据表容量、轮询） |
| POST | `api/slave/start`、`api/slave/stop` | 启动 / 停止从站 |
| GET | `api/slave/status` | 从站运行状态、各从站 ID 计数（`units`）与 `ignoreUnit` |
| GET | `api/datastore?unit=N` | 指定从站（缺省默认从站）的四区数据表快照 |
| PUT | `api/datastore/cell` | 按区写单个/连续单元（`unit` 字段指定从站，缺省默认从站） |
| POST | `api/datastore/clear` | 清空指定从站（`unit` 字段）的指定区或全部 |
| POST | `api/master/read`、`api/master/write` | 主站单次读 / 写 |
| POST | `api/master/poll/start`、`api/master/poll/stop` | 主站周期轮询启停 |
| GET | `api/master/status` | 主站状态与计数 |
| GET/DELETE | `api/logs` | 查询 / 清空通讯日志 |

错误统一返回 `{"error":{"code":"...","message":"..."}}`。

## 本地调试（ffos-app dev）

```bash
ffos-app dev . --listen 127.0.0.1:18090
# 浏览器访问 http://127.0.0.1:18090/apps/com.ffos.modbustool/
```

`dev` 会：

1. 校验应用目录；
2. 启动 `bin/server`，注入 `FFOS_APP_ID`、`FFOS_APP_DATA_DIR`（默认 `.ffos-dev/data`）、
   `FFOS_APP_CONFIG_DIR`（默认 `.ffos-dev/config`）、`FFOS_APP_SOCKET`（默认 `.ffos-dev/run/app.sock`），
   或 TCP 模式下注入 `FFOS_APP_PORT`；
3. 把 `/apps/<id>/*` 代理到上游（剥离前缀、保留 query），清洗客户端 `Cookie`/`X-Ffos-*`/`X-Forwarded-*`/`Forwarded`，
   注入模拟身份头 `X-Ffos-User-Id`、`X-Ffos-User`、`X-Ffos-Role`、`X-Ffos-App-Id` 与 `X-Forwarded-Prefix`；
4. 支持 HTTP 与 WebSocket；上游不可用返回 502 JSON 错误信封；Ctrl-C 退出并清理子进程与运行目录。

`ffos-app dev` 不做登录/CSRF 校验，仅限本机开发调试，不能用于生产。

## 应用授权 key（app-key.json）

ffos 安装应用时必须校验开发者向平台方申请的应用授权 key：`app-key.json`
由平台方用离线保管的 Ed25519 私钥签发，绑定 `manifest.json` 的 `id` 与 `name`。
模板本身不预置 `app-key.json`，也不包含任何平台私钥。

```bash
# 平台方初始化平台密钥对（只做一次；私钥 0600 离线保管）
ffos-app keygen --private /root/ffos-platform.key --public /root/ffos-platform.pub
# 将标准输出中的 app_public_key = "..." 行写入 ffos 的 /etc/ffos/config.toml 并重启

# 开发者提交 manifest（id + name）申请后，平台方一条命令签发（无需应用目录或 manifest 文件）
ffos-app sign --key /root/ffos-platform.key --id <manifest.id> --name "<manifest.name>" --out /root/ffos-platform
# --out 传目录：输出 <目录>/<manifest.id>/app-key.json，目录不存在自动创建
# 不传 --out：当前目录生成 app-key.json；也可传以 .json 结尾的具体文件路径
# 同时追加/更新私钥同目录授权列表 app-key-list.json（可用 --list 覆盖）；--manifest 模式仍兼容
# 开发者将 app-key.json 放到应用工程根目录，再校验与打包
ffos-app validate .
make pack
```

- 一个应用一枚 key，绑定 `manifest.id + manifest.name`（逐字节匹配）；同一 `id/name`
  的不同 `version` 共用原 key，修改 `id` 或 `name` 后必须重新申请签发。
- `app-key.json` 是公开签名文件，可按需随工程版本管理；**平台私钥绝不能提交到仓库或发给开发者**。
- 平台方每次签发会把公开记录（`appId`、`appName`、`alg`、`keyFile`、`authorizedAt`、`signature`）追加/更新到 `app-key-list.json`（默认平台私钥同目录，同一 `appId+appName` 原地更新），便于集中查看已授权应用。
- 缺失 `app-key.json` 仍可通过 `ffos-app validate` 与 `make pack`（方便开发期），但上传到
  ffos 安装时会返回 403 `APP_KEY_INVALID`；ffos 未配置 `app_public_key` 时安装返回 403
  `APP_KEY_UNCONFIGURED`。
- 授权只校验安装准入与 `id/name` 绑定，不对包内容签名；持有同 `id/name` 合法 key 的包替换不在本期防护范围。

## 打包与安装

```bash
make pack
# 等价于：ffos-app pack . dist/com.example.app.opkg
ffos-app validate .
```

把生成的 `.opkg` 上传到 ffos 应用中心安装，安装后访问 `/apps/<id>/`。
`pack` 只打包运行时白名单：`manifest.json`、`icon.svg`、`ui/`、`bin/server`，以及存在时的 `app-key.json`；源码 `server/`、构建文件、脚本与 README 等不会进入 `.opkg`（白名单内的 `ui/` 也跳过 `node_modules/`、`dist/`、测试脚本与 `.DS_Store`）。

静态应用（无 `server` 与 `service`）可直接用 `ui/` 目录实现页面：

```bash
ffos-app init mystatic --id com.example.static --name "Static App" --kind static
```

## 对接约定

- 服务应用只监听 `FFOS_APP_SOCKET`（Unix socket）或 `127.0.0.1:$FFOS_APP_PORT`，不要绑定公网地址。
- 工作目录是应用安装目录；读取前端文件请使用相对路径（如 `./ui/index.html`）。
- 页面与接口位于 `/apps/<id>/` 子路径下，前端资源与 API 请求必须使用相对路径。
- Host Bridge 消息（postMessage，`v: 1`）：
  - `ffos:context`（应用 → 桌面，请求上下文）；
  - `ffos:window.setTitle`、`ffos:notify`、`ffos:resize`、`ffos:open`（应用 → 桌面）。
- 应用数据写入 `FFOS_APP_DATA_DIR`，配置写入 `FFOS_APP_CONFIG_DIR`，不要写入程序目录。

## 常见错误

| 现象 | 处理 |
| --- | --- |
| `validate` 报 `ui/index.html` 缺失 | 静态应用必须有 `ui/index.html` |
| `validate` 报 `service.command[0]` 不可执行 | 先执行 `make build`，并保持 `bin/server` 可执行权限 |
| `pack` 报未构建占位脚本 | 先执行 `make build` |
| 安装返回 403 `APP_KEY_INVALID` | 应用到平台方申请并签发 `app-key.json`，放到工程根后重新打包；确认 `appId/appName` 与 manifest 一致 |
| 安装返回 403 `APP_KEY_UNCONFIGURED` | ffos 未配置 `app_public_key`，让平台管理员用 `ffos-app keygen` 生成并写入配置后重启 |
| 页面样式/脚本/接口 404 | 使用相对路径（`./app.js`、`api/hello`），不要以 `/` 开头 |
| 上游 502 | 检查 `bin/server` 是否构建成功、日志是否有监听失败 |
