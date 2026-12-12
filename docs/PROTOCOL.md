# ClashDog 线协议参考

出口拨号（`internal/tunnel`）与代理服务端（`internal/proxyd`）的线格式依据。
SS 部分经 **三个独立实现交叉验证**（2026-12 考证）：

| 实现 | 仓库路径 | 角色 |
|---|---|---|
| go-shadowsocks2 | `shadowsocks/go-shadowsocks2@master`（`shadowaead/`、`socks/`、`core/`） | 经典 AEAD 客户端参考 |
| sing-shadowsocks2 | `SagerNet/sing-shadowsocks2`（`shadowaead_2022/`、`internal/shadowio/`） | 2022 客户端参考（sing-box 在用） |
| shadowsocks-rust | `shadowsocks/shadowsocks-rust`（`crates/shadowsocks/src/relay/tcprelay/aead_2022.rs`） | 2022 双端参考（机场服务端主流实现） |

## 0. 地址序列化（SOCKS ATYP，各协议共用）

```text
0x01 │ IPv4 4B
0x03 │ 1B 域名长度 │ 域名
0x04 │ IPv6 16B
端口 │ 2B 大端
```

来源：go-shadowsocks2 `socks/socks.go`（`AtypIPv4=1`、`AtypDomainName=3`、`AtypIPv6=4`、`ParseAddr`）；
sing-box `SocksaddrSerializer` 同构。SS 经典首记录、SS2022 变长块、SOCKS5 请求/响应全部用此格式。

## 1. SOCKS5（proxyd 服务端；tunnel 不需要）

```text
问候   [0x05][nMethods][methods...]        客户端
选择   [0x05][0x00]                        服务端（仅 no-auth）
请求   [0x05][0x01][0x00][ATYP][addr][port 2B BE]
响应   [0x05][0x00][0x00][0x01][BND.ADDR][BND.PORT]
```

- CMD：`0x01` CONNECT / `0x02` BIND / `0x03` UDP ASSOCIATE（MVP 只做 CONNECT）
- 错误码：`0x01` 通用失败 … `0x07` 不支持的命令（`0x08`/`0x09` 见 gss2 常量）
- 绑定地址回 `0x00 + 4 零字节` 即可（客户端不校验）

来源：go-shadowsocks2 `socks/socks.go` 常量与 `Handshake`。

## 2. HTTP 代理（proxyd 服务端）

首字节嗅探：`0x05` → SOCKS5，其余 → HTTP。
MVP 只实现 `CONNECT host:port HTTP/1.1` → `HTTP/1.1 200 Connection established\r\n\r\n`，
绝对 URI（GET/POST `http://…`）后续补。

## 3. Shadowsocks 经典（SIP004 AEAD）

### 方法 → 密钥

| 方法 | keySize | AEAD 构造 |
|---|---|---|
| aes-128-gcm | 16 | `cipher.NewGCM(aes.NewCipher(key))` |
| aes-256-gcm | 32 | 同上 |
| chacha20-poly1305 | 32 | `chacha20poly1305.New(key)` |

- `SaltSize = max(16, keySize)`（aes-128 → 16，其余 32）
- **subkey = HKDF-SHA1(secret=psk, salt=salt, info="ss-subkey")[:keySize]**
  （`golang.org/x/crypto/hkdf` + `crypto/sha1`；gss2 `shadowaead/cipher.go:31-58`）

### 线格式

```text
[salt: SaltSize B 随机，明文]
然后每方向独立记录流，每记录：
  [2B BE 载荷长（≤0x3FFF，高 2 位须为 0）][Seal(这 2B)] [Seal(载荷)]
客户端首记录载荷 = 目标地址（§0）
```

- nonce：12B 全零起，每次 Seal/Open 后**小端 +1**；每记录耗 2 个 nonce（先长度后载荷）
- 载荷上限 16383（0x3FFF）
- 服务端 salt 重放检查（`CheckSalt`）——客户端不需要

来源：gss2 `shadowaead/stream.go`（`initWriter`/`initReader`/记录帧）、`shadowaead/cipher.go`、
`core/cipher.go`（aeadList）；shadowsocks-rust `relay/tcprelay/aead.rs` 同构。

## 4. Shadowsocks 2022（blake3）

### 方法与密钥

| 方法 | psk 长度 | AEAD 构造 |
|---|---|---|
| 2022-blake3-aes-128-gcm | 16 | `cipher.NewGCM(aes.NewCipher)` |
| 2022-blake3-aes-256-gcm | 32 | 同上 |
| 2022-blake3-chacha20-poly1305 | 32 | `chacha20poly1305.New`（**不是 NewX**，X 仅 UDP 用） |

- password 字段 = **base64(psk)**（链接里常见 URL 编码，先 `UrlUnescape`/`QueryUnescape` 再标准 base64 解码）
- psk 字节长度必须 = psk 长度表值（16/32），否则拒绝
- 多 psk（`:` 分隔）= EIH 扩展身份头——**MVP 单 psk，跳过**
- **sessionKey = blake3.DeriveKey(out, "shadowsocks 2022 session subkey", psk‖salt)**，长度 = psk 长度
  （依赖 `lukechampine.com/blake3`；sing-shadowsocks2 `shadowaead_2022/protocol.go:45-52`）
- AEAD nonce 12B 全零起，小端 +1，tag 16B
- maxPacketSize：ss-rust 用 0xFFFF，sing-box 用 bufsize−34，读端不设限——**ClashDog 取 16383**

### 请求（客户端 → 服务器）

```text
[requestSalt: 16/32B 随机，明文]
(EIH: (n−1)×16B 明文 —— 仅多 psk，MVP 跳过)
Seal₀ [1B 0x00 header-type][8B unix 秒 BE][2B varLen BE]          ← 定长块 11B
Seal₁ [addr §0][2B padLen BE][padding 随机][payload]               ← 变长块（裸 Seal！）
记录流 [2B chunkLen BE][Seal(chunkLen)][Seal(chunkData)] …        ← chunkLen ≤ 16383
```

- `varLen = len(Seal₁ 明文) = addrLen + 2 + padLen + payloadLen`
- `padLen ∈ [1,900]` 随机（payload < 900 时）
- nonce 连续：Seal₀=0、Seal₁=1、记录流从 2 起（同一 AEAD 对象贯穿）
- 定长块+变长块+剩余 payload 应**一次 Conn.Write 整体发出**（sing-box `writeRequest` 做法）

来源：sing-shadowsocks2 `shadowaead_2022/method.go:176-243`（writeRequest）、
`protocol.go:16-23`（常量）、`internal/shadowio/writer.go:36-74`；
ss-rust `aead_2022.rs:651-758`（`AssembleHeader` = 头块 + 裸首数据块同发）。

### 响应（服务器 → 客户端）

```text
[serverSalt: 16/32B，明文]
Seal₀ [1B 0x01][8B ts BE][serverSalt 回显（== requestSalt）][2B dataLen BE]
Seal₁ [dataLen B]                    ← 裸 Seal，无 2B 前缀（长度在头里）
记录流 [2B chunkLen BE][Seal(chunkLen)][Seal(chunkData)] …
```

- 校验：type==1；`|ts − now| ≤ 30s`；回显 salt == 自己发出的 requestSalt
- nonce：Seal₀=0、Seal₁=1、记录流 2,3,…
- **实现陷阱**：sing-box 用 `shadowio.Reader.ReadFixedBuffer` 读头块后，`r.cache` 里还剩
  头块尾部 2B（长度字段），随后的 `binary.Read(reader, 2B)` 消费的是 **cache 残留**而非记录帧。
  ClashDog 实现直接从解回头块末尾读 `dataLen` 即可，语义相同。
- ss-rust 客户端状态机同构：`ReadHeader → ReadData{length}(裸) → ReadLength(帧) → ReadData → …`

来源：sing-shadowsocks2 `shadowaead_2022/method.go:270-309`（readResponse）、
`internal/shadowio/reader.go:42-57,153-182`；ss-rust `aead_2022.rs:260-412`（poll_read_header）、
`198-258`（poll_read_decrypted 状态机）。

### UDP（MVP 不做）

chacha20poly1305.NewX、24B packet nonce（sessionId+packetId+counter）、滑动窗口防重放
（`PacketNonceSize=24`、`PacketMinimalHeaderSize=30`，见 ss22 `protocol.go`）。

## 5. Trojan / VLESS / VMESS / Hysteria2

随 tunnel 实现逐protocol 考证补全（对照 sing-box `protocol/*`、v2ray-core v5 `proxy/*`）。
参数键名以 clashparse 归一化后的 `Proxy.Extra` 为准（见 `docs/PLAN.md` 第六节）。

## 附：考证副本

2026-12 考证时存于 `%TEMP%`：`gss2-*.go`、`ss22-*.go`、`ssa-*.go`、`shadowio-*.go`、
`ssrust-aead_2022.rs`（内容要点已全部收录上文，副本仅作追溯）。