# SNMP Tool

一款简洁、离线可用的跨平台 SNMP 查询与 Trap 收发工具：**原生独立窗口**（macOS WKWebView / Windows WebView2），支持 MIB 导入与浏览、SNMP v1 / v2c / v3 全协议读写、Trap / Inform 的发送与接收。

- **开箱即用**：Windows 单文件免安装绿色版（x64 / arm64），macOS 通用 dmg（Intel + Apple Silicon）
- **数据不出本机**：本地窗口 + 仅监听 `127.0.0.1` 的本机服务，MIB 文件由本机直接读取
- **个人开发 · 作者：[撒啦嘿](https://github.com/Blackmamba11111)** · MIT License

[![Release](https://img.shields.io/github/v/release/Blackmamba11111/snmp-tool?display_name=tag&sort=semver)](https://github.com/Blackmamba11111/snmp-tool/releases/latest)
[![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20macOS-1f6feb)](#下载)
[![Go](https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white)](#从源码构建)
[![License](https://img.shields.io/badge/license-MIT-green)](LICENSE)

---

## 下载

最新版本 **v1.0.2**（2026-12-21）：[Releases 发布页](https://github.com/Blackmamba11111/snmp-tool/releases/latest)

| 平台 | 下载文件 | 大小 | 说明 |
| --- | --- | --- | --- |
| Windows 10/11 x64 | [SNMPTool-1.0.2-windows-x64.exe](https://github.com/Blackmamba11111/snmp-tool/releases/download/v1.0.2/SNMPTool-1.0.2-windows-x64.exe) | 7.3 MB | 单文件绿色版，双击即用 |
| Windows 11 ARM64 | [SNMPTool-1.0.2-windows-arm64.exe](https://github.com/Blackmamba11111/snmp-tool/releases/download/v1.0.2/SNMPTool-1.0.2-windows-arm64.exe) | 6.6 MB | 适用于骁龙等 ARM64 设备 |
| macOS 11+ | [SNMPTool-1.0.2-macOS-universal.dmg](https://github.com/Blackmamba11111/snmp-tool/releases/download/v1.0.2/SNMPTool-1.0.2-macOS-universal.dmg) | 6.2 MB | Intel / Apple Silicon 通用 |
| 校验清单 | [SHA256SUMS.txt](https://github.com/Blackmamba11111/snmp-tool/releases/download/v1.0.2/SHA256SUMS.txt) | 303 B | 三个安装包的 SHA-256 |

SHA-256：

```text
32e1a2947395d26c5af8b6cef8225f27712729888383a9f2aae9108918c53d53  SNMPTool-1.0.2-macOS-universal.dmg
30a30093e230de42dccf630041d0c07fd95f5a19a2e71d81a4ce6b1ed864795c  SNMPTool-1.0.2-windows-x64.exe
42e91ff5580f10aea3a552da57449bc6f149df70743888335f8de6591cbe7f8f  SNMPTool-1.0.2-windows-arm64.exe
```

校验方式：

```powershell
# Windows PowerShell
Get-FileHash .\SNMPTool-1.0.2-windows-x64.exe -Algorithm SHA256
```

```bash
# macOS
shasum -a 256 SNMPTool-1.0.2-macOS-universal.dmg
```

### 安装与首次启动

**Windows**

1. 将 exe 放到任意目录（建议非系统盘），双击运行，无需安装、不写注册表；删除文件即卸载。
2. 首次运行若出现 SmartScreen 提示，选择「更多信息 → 仍要运行」。
3. 程序优先使用系统 WebView2 渲染窗口；目标机未安装 WebView2 运行时时自动回退到本机 Edge / Chrome 应用窗口，再回退默认浏览器。
4. 支持同时打开多个实例，每个实例使用独立端口与独立 WebView2 数据目录，互不干扰。

**macOS**

1. 双击 dmg，将 `SNMP Tool.app` 拖入 `Applications`。
2. 本程序为 ad-hoc 签名、未做 Apple 公证，首次启动请**右键 → 打开**；若仍被拦截，到 `系统设置 → 隐私与安全性 → 仍要打开`。
3. 关闭窗口即退出；也可点击界面右下角「退出」。

> 两个平台的程序内都带「关于」对话框：点击顶栏版本徽标或状态栏版本号，可查看历次更新、作者与个人免责声明。

---

## 功能特性

| 维度 | 支持范围 |
| --- | --- |
| SNMP 版本 | v1 / v2c / v3（USM） |
| 查询操作 | GET、GETNEXT、GETBULK、WALK、SUBTREE（子树遍历）、SET |
| 通知发送 | v1 Trap、v2c Trap、v2c Inform、v3 Trap、v3 Inform |
| 通知接收 | v1 / v2c / v3 Trap 与 Inform，UDP + TCP |
| v3 认证协议 | MD5、SHA-1、SHA-224、SHA-256、SHA-384、SHA-512 |
| v3 加密协议 | DES、AES-128、AES-192、AES-256、AES-192C、AES-256C |
| 传输层 | UDP（默认）、TCP（收发均支持） |
| MIB | 内置 4 个基础模块 96 个节点；支持导入厂商 MIB（SMIv1 / SMIv2） |

**MIB 浏览**

- 左侧「MIB 库」下拉框可按模块查看：只展示该模块自己的节点，搜索同步限定在该模块内
- 单击树节点在侧栏展开**节点详情**：宏、模块、OID、语法、基础类型、访问权限、状态、单位、默认值、索引、扩充、实例后缀、实例 OID、DESCRIPTION
- 模块表支持「浏览」与「导出」——导出该模块全部节点为 CSV
- 导入 MIB 时自动提示缺失依赖；支持多条导入、乱序导入、前向引用

**易用性**

- 结果表支持复制 OID、导出 CSV / JSON；Timeticks 自动换算为可读时间，符号名自动回填
- 会话自动保存：连接与 v3 参数、当前标签页、操作类型、OID 输入、SET 变量、上次查询结果、Trap 发送字段与变量绑定、接收页设置与接收记录、MIB 库与选中节点，重启后恢复
- v3 错误给出中文诊断（用户名不存在、认证失败、解密失败、超时及可能原因等）

---

## 使用方法

界面分为顶栏连接参数、左侧 MIB 树与详情面板、右侧四个标签页：**查询 / Trap 发送 / Trap 接收 / MIB 管理**。

### 1. 查询（GET / GETNEXT / GETBULK / WALK / SUBTREE / SET）

1. 顶栏填写目标主机、端口（默认 161）、版本、community（v3 时 community 置灰）。
2. 选择操作类型：
   - `GET` / `GETNEXT`：逐行填写 OID（支持 `sysDescr`、`ifDescr.1`、`1.3.6.1.2.1.1.1.0` 三种写法），标量自动补 `.0`；
   - `GETBULK`：可设置 `Max Repetitions` 与最大行数；
   - `WALK` / `SUBTREE`：自动遍历子树，输入子树根即可；
   - `SET`：在「SET 变量」区逐条填写 OID、类型与值。
3. 点击「执行」或按 `⌘/Ctrl + Enter`。
4. 左侧树双击节点可直接查询；单击节点显示详情后，可点「查询该节点」或「填入查询」。

示例：查询本机设备的系统描述

```text
主机: 192.168.1.1    端口: 161    版本: v2c    community: public
操作: GET
OID:  sysDescr.0
```

### 2. SNMPv3 配置

仅当顶栏版本选择 **v3** 时，「v3 参数」按钮才可点击（v1 / v2c 下置灰）。点击后填写：

| 参数 | 说明 |
| --- | --- |
| 用户名 | 设备 USM 用户名 |
| 安全级别 | `noAuthNoPriv` / `authNoPriv` / `authPriv` |
| 认证协议 / 认证密码 | 仅 `authNoPriv` / `authPriv` 生效；MD5 / SHA / SHA224 / SHA256 / SHA384 / SHA512 |
| 加密协议 / 加密密码 | 仅 `authPriv` 生效；DES / AES128 / AES192 / AES256 / AES192C / AES256C |
| Context Name / Context Engine ID / Engine ID | 可选，一般留空 |

> **关键提示**：v3 的安全级别、认证协议、认证密码、加密协议、加密密码必须与设备 USM 用户**完全一致**。
> 例如设备用户是 `MD5 + DES`，界面默认可能是 `SHA + AES`，需要改为与设备一致后重试。
> 部分设备在认证或解密不通过时静默丢弃报文，表现为超时；请逐项核对设备侧配置与本机 v3 参数。

### 3. Trap 发送

1. 切到「Trap 发送」标签页，选择形态：`Trap v2c`、`Inform`、`Trap v1`。
2. 目标端口固定为 162（标准 Trap 端口），发送目标使用顶栏的主机与版本/community/v3 参数。
3. 填写通知 OID（默认 `snmpTrapOID.0`；如 `1.3.6.1.6.3.1.1.5.3` = linkDown）与变量绑定。
4. `Trap v1` 额外填写 Enterprise、Agent 地址、Generic Trap（0–6）、Specific Trap。
5. `Inform` 会等待对端回执，回执中的变量绑定显示在结果区；超时表示对端未应答。

### 4. Trap 接收

1. 切到「Trap 接收」标签页（此时顶栏连接参数整组置灰，因为接收不使用它们）。
2. 填写监听端口（日常测试建议 1620 以上；端口 162 属特权端口，macOS 需 `sudo` 启动，Windows 需管理员身份运行）。
3. 需要 TCP 接收时勾选「TCP」。
4. 接收 v3 Trap 时，在「v3 解密用户」区填写与发送端一致的 userName、认证协议/密码、加密协议/密码；可配置多个用户。
5. 点击「开始监听」。收到的 Trap / Inform 实时进入「接收记录」，点击条目可展开变量绑定；可随时停止或清空。

### 5. MIB 管理

- 点击「导入 MIB 文件」（macOS 为原生文件选择框，可多选），或把 `.mib` 文件拖到页面。
- 导入厂商私有 MIB 时，请**一次性选中主模块及其全部依赖**（常见依赖：`SNMPv2-SMI`、`SNMPv2-TC`、`SNMPv2-MIB`、`IF-MIB`）；表内「缺失依赖」列会标出未解析引用，补齐后重新导入即可关联。
- 「恢复内置库」清空所有导入内容，回到出厂状态。
- 在左侧「MIB 库」下拉框选择模块即可按模块浏览；模块表的「浏览 / 导出」提供同样入口与 CSV 导出。

### 6. 会话保存、多开与退出

- 每次修改后约 0.3 秒自动保存；点「退出」时强制落盘。
- 状态文件：macOS `~/Library/Application Support/SNMPTool/state.json`，Windows `%APPDATA%\SNMPTool\state.json`（权限 0600，明文保存 v3 认证/加密密码与解密用户密码，请勿外传该文件）。
- 环境变量 `SNMPTOOL_STATE` 可重定向状态文件，设为 `-` 关闭持久化。
- 原生窗口关闭立即退出；回退到浏览器场景下，页面关闭后约 40 秒内进程自动结束。导入的厂商 MIB 与会话期间启用的 Trap 监听不跨重启保留。

---

## 更新日志

历次更新同时展示在程序内「关于」对话框（点击版本号打开）。

### v1.0.2 · 2026-12-21

- **修复 Windows 每次打开出现两个进程、其中一个打不开的问题**：每个实例使用独立 WebView2 数据目录，多开时各自初始化互不干扰
- 启动前预检 WebView2 运行时；原生窗口创建失败时销毁遗留空白窗口再回退 Edge / Chrome，不再留下无窗口进程
- 界面心跳与事件流保活：窗口或回退浏览器标签关闭后进程自动退出，并清理本实例 WebView2 数据目录

### v1.0.1 · 2026-12-18

- 版本为 v1 / v2c 时「v3 参数」按钮置灰不可点击，仅 v3 可配置
- 切到「Trap 接收」页时顶栏主机 / 端口 / 版本 / community / v3 参数整组置灰
- 退出后完整保存上一次会话（后端 `state.json`），不再依赖会随随机端口失效的 localStorage
- 新增版本号显示；点击版本可查看历次更新、作者「撒啦嘿」与个人免责声明

### v1.0.0 · 2026-12-14

- 首次发布：原生独立窗口的 SNMP 查询与 Trap 收发工具（macOS 通用 dmg，Windows x64 / arm64 绿色 exe）
- 支持 v1 / v2c / v3，GET / GETNEXT / GETBULK / WALK / SUBTREE / SET，Trap / Inform 收发
- MIB 导入、左侧「MIB 库」选择器、按模块浏览、节点详情面板与模块 CSV 导出
- 修复 SNMPv3 凭据持久化、取消对话框误保存、安全级别协议屏蔽与中文错误诊断

> 说明：Releases 中的安装包为当前最新 v1.0.2；早期版本 1.0.0 / 1.0.1 的二进制已在迭代中由新版本覆盖，历史改动记录完整保留在上表、Release 说明与程序内「关于」对话框中。

---

## 从源码构建

环境要求：

- Go **1.26+**
- 构建 macOS 包：macOS + Xcode 命令行工具（CGO 用于原生 WKWebView）、`lipo`
- 构建 Windows exe：`rsrc`（嵌入图标和清单）：`go install github.com/akavel/rsrc@latest`
- 依赖会通过 Go module 下载；打包脚本默认使用 `GOPROXY=https://goproxy.cn,direct`，海外环境可自行修改

```bash
# 运行测试与静态检查
go vet ./...
go test ./...

# 开发模式运行（原生窗口；--browser 用系统浏览器；--headless 仅启动本地服务）
go run .
go run . --port 16161 --route "module=IF-MIB&oid=1.3.6.1.2.1.2.2.1.8"
go run . --headless --port 16161

# 打包全部产物到 dist/（dmg + Windows x64 / arm64 exe + SHA256SUMS.txt）
./build/package.sh

# 仅交叉编译 Windows exe
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui -s -w" -o SNMPTool-windows-x64.exe .
```

常用启动参数：

| 参数 | 说明 |
| --- | --- |
| `--port N` | 指定本地 HTTP 端口（默认 0，自动选择空闲端口） |
| `--headless` | 仅启动本机服务，不打开窗口（配合 `--port` 便于脚本/测试） |
| `--browser` | 使用系统浏览器打开，而不是内置窗口 |
| `--route "module=IF-MIB&oid=..."` | 启动时附加查询串，定位 MIB 模块与节点 |
| `--version` | 打印版本号后退出 |

### 目录结构

```text
.
├── main.go                     # 启动入口：本地服务、窗口、活性看门狗、状态文件路径
├── internal/
│   ├── api/                    # HTTP API、状态持久化、活性监控、MIB 接口
│   ├── desktop/                # 原生窗口与文件选择框（macOS WKWebView / Windows WebView2 / 回退浏览器）
│   ├── mib/                    # 自研 SMIv1/SMIv2 解析器、MIB 存储与内置模块
│   └── snmpcli/                # SNMP 查询与 Trap/Inform 收发引擎（gosnmp）
├── web/                        # 前端界面（原生 HTML / CSS / JS，无构建步骤）
├── assets/                     # 应用图标与生成脚本
├── build/                      # 打包脚本与 Windows 清单
├── 交付说明.md                  # 详细交付说明、验证记录与已知限制
├── LICENSE                     # MIT
└── README.md
```

更多细节、完整验证记录与已知限制见 [交付说明.md](交付说明.md)。

---

## 已知限制

- **TCP 上的 Inform 不回执**：TCP 仅用于接收设备主动推送的 Trap，Inform 请走 UDP。
- **v3 参数必须与设备一致**：安全级别、认证/加密协议与密码、Context Name 任一不符都会失败；部分设备对失败报文静默丢弃，表现为超时。
- **Windows exe 未在真实 Windows 机器上复验**：1.0.2 针对多开与回退路径的修改经过代码审查、单元测试、交叉编译与产物校验，但开发环境为 macOS；如仍出现异常双进程，请附 `%TEMP%\snmptool.log` 与进程命令行信息反馈。
- **Windows 回退浏览器模式下**：标签页关闭后约 40 秒进程自动退出；若希望长时间保留 Trap 监听，请保持页面打开（可最小化）。
- **状态文件明文保存凭据**（权限 0600）；如凭据敏感，请使用 `SNMPTOOL_STATE=-` 启动禁用持久化。
- **MIB 解析**覆盖 SMIv1/SMIv2 常用语法；极少数厂商自定义语法可能无法完全解析，不影响已解析部分使用。

---

## 作者与免责声明

- **个人开发 · 作者：撒啦嘿**
- 本项目按「现状」提供，不作任何明示或暗示的担保；使用本工具进行网络探测、配置变更（SET）或通知发送时，请确保已获得目标设备与网络的合法授权，并自行承担由此产生的风险与责任。
- 完整免责声明见程序内「关于」对话框及 [交付说明.md](交付说明.md)。

## License

[MIT](LICENSE) © 2026 撒啦嘿
