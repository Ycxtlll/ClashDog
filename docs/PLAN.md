# ClashDog — 技术选型与开发规划

轻量级纯 TUI 的 Clash 订阅管理器：管理多个机场订阅，解析**配额 / 到期时间 / 节点列表**，
按订阅独立间隔**定时自动刷新**，支持节点延迟测试。出站请求（拉订阅等）可配置全局
HTTP/HTTPS/SOCKS5 代理。

## 一、技术选型

| 层 | 选型 | 理由 |
|---|---|---|
| 语言 | **Go 1.27** | Clash 生态原生是 Go（mihomo / Clash.Meta / sub-web），订阅格式与解析"母语级"；单静态二进制，零运行时依赖 |
| TUI | **Bubble Tea + Bubbles + Lip Gloss**（charmbracelet） | Go TUI 事实标准；Bubbles 提供 textinput / spinner，Lip Gloss 提供样式 |
| 订阅解析 | `gopkg.in/yaml.v3` + 标准库 | Clash 订阅为 YAML；兼容 base64 包裹、proxy-links（ss/vmess/trojan/vless/hy2）兜底 |
| HTTP | 标准库 `net/http` | 自定义 UA、`ProxyURL`（http/https/socks5 通吃）、超时控制 |
| 定时调度 | 标准库 `time.Ticker` 自研 | 每订阅独立 interval，无需 gocron 级依赖 |
| 延迟测试 | 自研并发探测 | TCP dial（+TLS 握手）近似延迟，无需 Clash 在运行 |
| 字符串宽度 | `mattn/go-runewidth` | CJK 宽字符对齐 |

### 范围界定

- ✅ 订阅管理：增删改，每订阅独立 UA / 刷新间隔 / 自定义 headers
- ✅ 配额与到期：`subscription-userinfo` 响应头解析（upload/download/total/expire）
- ✅ 定时自动刷新：后台调度器 + 状态栏下次刷新倒计时
- ✅ 节点列表 + 延迟测试（TCP/TLS 探测，并发）
- ✅ 全局代理设置：`http://`、`https://`、`socks5://`（用于拉取订阅等出站）
- ✅ 对外代理服务：mixed-port（SOCKS5 + HTTP 同端口）经出口节点转发（ss/trojan/vless）
- ❌ 全局/系统代理开关（不需要）
- ❌ Clash RESTful API 集成、切节点（第一版不需要）

## 二、架构

```
ClashDog/
├── main.go                    # 入口：TUI 默认 / refresh 无头模式 / test / version
├── internal/
│   ├── config/                # config.yaml 读写、订阅模型、interval 解析
│   ├── app/                   # 装配层：config+store+fetcher+scheduler，RefreshSub 核心流程
│   ├── subfetch/              # HTTP 拉取（代理/UA/超时）+ subscription-userinfo 解析
│   ├── clashparse/            # YAML / base64 / proxy-links → Profile{Proxies,Groups,Quota}
│   ├── store/                 # 持久化：data/state.yaml + data/profiles/<name>.yaml 缓存
│   ├── scheduler/             # 每订阅 ticker 调度，结果经 channel 推给 TUI
│   ├── latency/               # 并发 TCP/TLS 延迟探测
│   └── ui/                    # Bubble Tea：主页/详情/表单/帮助/确认/代理设置
├── docs/PLAN.md
├── build.ps1                  # 构建脚本（-trimpath -s -w + 版本号注入）
└── dist/                      # 构建产物（gitignore）
```

数据流：

```
scheduler ──(ticker/手动 Trigger)──► app.RefreshSub(ctx, name)
                                        │  subfetch.Fetch(url, ua, headers, proxy)
                                        │  clashparse.Parse(body)  (+ userinfo 头)
                                        │  store.SaveProfile / SaveState
                                        ▼
                                   chan scheduler.Result ──► ui (resultMsg)
ui ──t──► latency.TestAll(profile) ──chan latency.Result──► ui 逐节点回填
```

## 三、配置格式（%APPDATA%\ClashDog\config.yaml，`-config` 可覆盖）

```yaml
proxy: http://127.0.0.1:7890   # 全局出站代理：http/https/socks5，可留空
refresh:
  interval: 6h                 # 默认刷新间隔
  on_start: true               # 启动时刷新全部
subs:
  - name: 机场A
    url: https://example.com/sub?token=xxx
    ua: ClashforWindows/0.20.39  # 可省略，默认此值
    interval: 12h                # 可省略，默认取 refresh.interval
    headers: {}                  # 可选自定义请求头
    enabled: true                # 可省略，默认 true
```

## 四、里程碑

| # | 内容 | 状态 |
|---|---|---|
| M0 | git init + Go 1.27.5 安装 + 项目骨架 | ✅ |
| M1 | config 层 + 订阅模型 + 全局代理设置 | ✅ |
| M2 | subfetch / clashparse / store（YAML、base64、links、userinfo） | ✅ |
| M3 | scheduler 定时刷新 | ✅ |
| M4 | latency 并发延迟测试 | ✅ |
| M5 | TUI：主页 / 详情 / 表单 / 帮助 / 确认 / 代理设置 | ✅ |
| M6 | main.go 接线（TUI + refresh/test 无头命令）、测试、构建、README | ✅ |
| M7 | 全中文界面 | ✅ |
| M8 | 全屏布局 + 底部操作栏 + 首次启动引导导入 + 按键精简（仅主键盘区域） | ✅ |
| M9 | 图标：边牧扒墙（几何风格，`assets/` + `scripts/make-icon.py`），rsrc 内嵌 Windows exe | ✅ |
| M10 | 引导页简化为说明（按 a 添加）+ 列表滚动跟随选中项（↑↓ N 项提示）+ 详情页服务器列宽溢出修复（延迟不再被挤出屏幕） | ✅ |
| M11 | UI 美化五轮：R1 主页（选中行全宽 237 / 配额条+百分比 / 到期分色）· R2 详情（服务器列 30 不截端口 / 类型配色 / 分组合并 +N / 延迟数字分色）· R3 弹层面板化（bg 236 + 内边距 + 边框 238 / 帮助重排 / 确认框红▸ / 焦点标签）· R4 状态栏三段式 + 键帽式操作栏（窄屏按 chip 丢弃）· R5 打磨（类型列宽 10 / 文档） | ✅ |
| M12 | 代理服务端首版：mixed-port 对外 HTTP CONNECT + SOCKS5，经订阅出口节点转发（ss 经典/2022、trojan、vless 已落地；config/app/TUI 接线） | ✅ |
| M13 | 出口补齐：vmess AEAD、hysteria2（QUIC）、ws/grpc 传输、reality、UDP ASSOCIATE、按 URL 分流 | ⬜ |
| M14 | 闭环体验：直连/规则/全局模式（router 包 + 订阅 rules 解析）、连接日志视图（l）、代理面板简化为一键开关（高级项折叠） | ✅ |

## 五、快捷键

仅使用主键盘区域按键；底部操作栏实时显示当前视图可用按键。

| 视图 | 键 | 动作 |
|---|---|---|
| 引导 | a | 打开添加订阅表单 |
| 引导 | Enter / Esc | 跳过 |
| 主页 | ↑/↓ 或 j/k | 选择订阅 |
| 主页 | Enter | 进入节点详情 |
| 主页 | r / R | 刷新当前 / 全部 |
| 主页 | a / e / d | 添加 / 编辑 / 删除订阅 |
| 主页 | s | 代理面板：开关 / 模式 / 出口（ 展开高级项） |
| 主页 | m | 切换模式 直连 → 规则 → 全局 |
| 主页 | l | 连接日志 |
| 主页 | ? | 帮助；q 退出 |
| 详情 | ↑/↓ j/k | 浏览节点 |
| 详情 | / | 按名称过滤 |
| 详情 | Enter | 设为出口节点 |
| 详情 | t / r | 延迟测试 / 刷新 |
| 详情 | e / d | 编辑 / 删除；Esc 返回 |
| 表单 | Tab | 切换字段；Enter 保存；Esc 取消 |

## 六、代理服务端（M12）

ClashDog 对外提供代理：**mixed-port** 监听，HTTP CONNECT / 绝对 URI 与 SOCKS5 共用一个端口
（首字节嗅探：`0x05` → SOCKS5，其余 → HTTP），每条连接经选定**出口节点**转发。
只需代理端口——不做系统代理、TUN、RESTful API。

### 架构

```text
app 应用侧                     proxyd 服务端                 tunnel 出口拨号
┌─────────────┐   浏览器/curl  ┌──────────────────┐         ┌──────────────────┐
│ config.yaml │──► :7890 ────►│ 嗅探 → SOCKS5/HTTP│─ Dial ─►│ ss / trojan /    │
│ proxyd:     │               │ 解析 target       │  (ctx,  │ vless / vmess /  │
│  listen     │               │ 双向 relay        │   Proxy,│ hysteria2        │
│  egress     │               │ 连接计数          │  target)│ (+ ws 传输)      │
└─────────────┘               └──────────────────┘         └──────────────────┘
```

- `internal/proxyd` — 监听 / 首字节嗅探 / SOCKS5+HTTP 解析 / 双向 relay / 统计
- `internal/tunnel` — 拨号器注册表 `Dial(ctx, Proxy, target)`；协议参数取自 `Proxy.Extra`
  （YAML 路径全量保留，链接路径归一化提取）
- `config.proxyd`：`listen`（如 `127.0.0.1:7890`，留空 = 关闭）、`egress`（节点名，留空 = 首个节点）
- `app`：`StartProxyD/StopProxyD`；`ResolveEgress` 按名扫描缓存 profile（拨号时解析）
- TUI：详情 `Enter` = 设为出口；`s` 面板 4 字段（抓取代理/默认间隔/代理监听/出口节点）；
  状态栏右侧 `⛁ 抓取代理 · ⇄ 监听 → 出口 · 路径`

### 线协议参考

已考证线格式（SS 经典 SIP004 / SS2022 双端、地址序列化、SOCKS5）见 **`docs/PROTOCOL.md`**，
其余协议随实现补入。

### 协议支持矩阵（随实现更新）

| 协议 | 参数 | 状态 |
|---|---|---|
| shadowsocks | AEAD（aes-128/256-gcm、chacha20-poly1305）+ 2022-blake3（aes-128/256、chacha20） | ✅ TCP |
| trojan | tls + sha224 认证（password） | ✅ TCP |
| vless | tcp / tls + uuid（无 Vision/flow，见 PROTOCOL.md §5.2） | ✅ TCP |
| vmess | tcp/tls + AEAD | 🔨 下一里程碑 |
| hysteria2 | quic-go + obfs | ⬜ |
| ws/grpc 传输、reality、UDP ASSOCIATE、组出口 | — | 规划 |