# 🐕 ClashDog

![ClashDog icon](<assets/icon-128.png>)

轻量级纯 TUI 的 **Clash 订阅管理器**：管理多个机场订阅，解析**配额 / 到期时间 / 节点列表**，
按订阅独立间隔**定时自动刷新**，支持节点延迟测试；并可将订阅节点**对外提供为代理**：
mixed-port（SOCKS5 + HTTP CONNECT 同端口）经选定出口节点转发，浏览器/curl 即插即用。
出站请求（拉订阅等）可配置全局 HTTP/HTTPS/SOCKS5 代理 —— 不需要系统代理、不需要 Clash 在运行。

- **单二进制约 8 MB**，零运行时依赖（Windows / macOS / Linux）
- TUI：**[Bubble Tea](https://github.com/charmbracelet/bubbletea)** + Bubbles + Lip Gloss
- 订阅解析：Clash YAML / base64 包裹 / proxy-links（ss、vmess、trojan、vless、hysteria2…）
- 延迟测试：并发 TCP(+TLS) 探测，无需 clash 实例

## 功能

| | |
|---|---|
| 📋 订阅管理 | 增删改，每订阅独立 UA / 刷新间隔 / 自定义 headers / 启用开关 |
| 📊 配额与到期 | 解析 `subscription-userinfo` 响应头，配额进度条 + 到期天数倒计时 |
| ⏰ 定时自动刷新 | 后台调度器按订阅间隔刷新，状态栏显示下次刷新倒计时 |
| 🌐 多种订阅格式 | Clash YAML、base64、proxy-links 自动识别 |
| 📡 节点延迟测试 | 详情页 `t` 键并发探测（TCP，TLS 节点附加握手） |
| ⛁ 全局代理 | `http://` / `https://` / `socks5://`，`s` 键随时切换 |
| ⇄ 对外代理服务 | mixed-port（SOCKS5 + HTTP 同端口）经出口节点转发，`s` 面板开启，详情 `Enter` 选出口 |
| 💾 本地缓存 | 解析结果缓存于 `data/profiles/`，启动秒开节点列表 |
| 🖥 无头模式 | `refresh` / `test` 子命令，可脚本化 |
| 🚀 首次启动引导 | 说明页按 `a` 添加第一个订阅，名称按域名自动生成 |
| 🖥 全屏 TUI | 正文撑满窗口，底部操作栏实时显示当前视图可用按键 |

## 构建

需要 Go ≥ 1.22（开发于 1.27）：

```powershell
.\build.ps1                          # → dist\clashdog.exe
$env:VERSION="v0.1.0"; .\build.ps1  # 指定版本号
# 或直接：
go build -trimpath -ldflags "-s -w" -o dist\clashdog.exe .
```

> Windows 图标：`build.ps1` 在图标比 `resource.syso` 新时自动经 `go tool rsrc`
> 从 `assets/favicon.ico` 生成并链接进 exe（rsrc 以 tool 依赖声明在 go.mod，不进二进制）。
> 重绘图标：改 `scripts/make-icon.py` 后运行 `python scripts\make-icon.py`，
> 重新生成 `assets/` 下全部尺寸（SVG + PNG + ico）。

## 使用

```text
clashdog                     启动 TUI
clashdog refresh [-s NAME]   无头刷新全部（或指定订阅），打印汇总表
clashdog test [-s NAME]      延迟测试某订阅的节点
clashdog version             版本
```

`-config PATH` 可用于任意命令，默认 `%APPDATA%\ClashDog\config.yaml`（XDG 下为 `~/.config/ClashDog/config.yaml`）。

### 冒烟测试

```powershell
python scripts\fake-sub.py                                    # 终端 1：假订阅服务器
.\dist\clashdog.exe refresh -config scripts\smoke-config.yaml # 终端 2
```

## 配置

```yaml
proxy: http://127.0.0.1:7890    # 全局出站代理，可留空（直连）
refresh:
  interval: 6h                  # 默认刷新间隔
  on_start: true                # 启动时自动刷新全部订阅
proxyd:
  listen: 127.0.0.1:7890        # mixed-port 监听地址（SOCKS5/HTTP 同端口），留空 = 关闭对外代理
  egress: HK 01                 # 出口节点名，留空 = 使用缓存中的首个节点
subs:
  - name: 机场A
    url: https://example.com/sub?token=xxx
    ua: ClashforWindows/0.20.39 # 可选，默认此值（Clash UA 让机场面板返回 YAML 格式）
    interval: 12h               # 可选，默认取 refresh.interval
    headers: {}                 # 可选自定义请求头
    enabled: true               # 可选，默认 true
```

间隔支持 `30m` / `12h` / `7d` 这类写法。

### 对外代理

`s` 面板填写「代理监听」后回车即开启：浏览器代理填 `socks5://127.0.0.1:7890`，
或命令行：

```powershell
curl -x socks5h://127.0.0.1:7890 https://example.com
curl -x http://127.0.0.1:7890 -p https://example.com   # 同一端口兼容 HTTP CONNECT
```

流量经出口节点转发（详情页 `Enter` 设置出口，状态栏 `⛁ 抓取代理 · ⇄ 监听 → 出口` 可见）。
当前已支持 ss（经典 AEAD + 2022-blake3）、trojan、vless 出口；vmess / hysteria2 / ws 传输在后续里程碑。
出口节点解析自最近一次刷新的缓存，刷新订阅后自动生效。

## 快捷键

所有按键均在主键盘区域；屏幕底部操作栏会实时显示当前视图的可用按键。

| 视图 | 键 | 动作 |
|---|---|---|
| 引导 | `a` | 打开添加订阅表单 |
| 引导 | `Enter` / `Esc` | 跳过，进入主页 |
| 主页 | `↑` `↓` / `j` `k` | 选择订阅 |
| 主页 | `Enter` | 进入节点详情 |
| 主页 | `r` / `R` | 刷新当前 / 全部订阅 |
| 主页 | `a` / `e` / `d` | 添加 / 编辑 / 删除订阅 |
| 主页 | `s` | 代理与出口设置（4 字段面板） |
| 主页 | `?` | 帮助；`q` 退出 |
| 详情 | `↑` `↓` / `j` `k` | 浏览节点 |
| 详情 | `/` | 按名称过滤节点 |
| 详情 | `Enter` | 设为出口节点（对外代理经此节点转发） |
| 详情 | `t` | 延迟测试 |
| 详情 | `r` / `e` / `d` | 刷新 / 编辑 / 删除 |
| 详情 | `Esc` | 返回主页 |
| 表单 | `Tab` | 切换字段；`Enter` 保存；`Esc` 取消 |

> 注：添加订阅时 **URL 优先**（焦点默认在 URL），名称留空则按域名自动生成。

## 项目结构

```text
ClashDog/
├── main.go                # 入口：TUI / refresh / test / version
├── internal/
│   ├── app/               # 装配层：RefreshSub 核心流程
│   ├── config/            # config.yaml 读写、订阅模型
│   ├── subfetch/          # HTTP 拉取（代理/UA）+ userinfo 头解析
│   ├── clashparse/        # YAML / base64 / links → Profile
│   ├── store/             # state.yaml + profiles/ 缓存
│   ├── scheduler/         # 每订阅 ticker 调度
│   ├── latency/           # 并发 TCP/TLS 探测
│   ├── tunnel/            # 出口拨号器：ss（经典/2022）、trojan、vless
│   ├── proxyd/            # mixed-port 服务端：SOCKS5 + HTTP CONNECT
│   └── ui/                # Bubble Tea 界面
├── scripts/               # 冒烟测试脚本 + 图标生成器
├── assets/                # 图标：icon.svg + PNG 多尺寸 + favicon.ico
├── docs/PLAN.md           # 技术选型与规划
└── build.ps1
```

## 开发

```powershell
go test ./...
go vet ./...

# 帧渲染：12 张 UI 快照写入 %TEMP%\cd-frames\（目视检查用）
$env:CLASHDOG_FRAMES = "1"
go test ./internal/ui/ -run TestWriteFrames -count=1   # -count=1 必需：go test 缓存不感知 env 门控
```

设计细节见 [docs/PLAN.md](docs/PLAN.md)。

> 说明：延迟测试是 TCP 拨号（TLS 节点附加握手）近似值，与机场面板的 URL Test 同源原理，
> 反映的是节点连通性与 RTT，不经过节点内部代理链路。