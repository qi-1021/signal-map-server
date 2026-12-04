# 信号地图 / Signal Map

> 一个开源的移动网络质量测量与覆盖地图项目。Android 客户端采集 4G/5G 信号、
> 时延、吞吐、抖动与丢包，服务端按 H3 格网聚合，输出可平滑着色的覆盖地图，
> 并支持多个自建实例之间同步匿名格网贡献。

- 客户端仓库：<https://github.com/qi-1021/signal-map-android>
- 服务端仓库：<https://github.com/qi-1021/signal-map-server>
- 代码许可证：AGPL-3.0-or-later
- 聚合地图数据许可证：ODbL-1.0（部署者需在实例中声明）

## 1. 产品边界

客户端只支持 Android。核心流程有两个：

1. **单点测量**：获取一次定位与当前蜂窝网络状态，向项目探针发起一组小规模
   测速，保存结果并立即显示在个人地图上。
2. **持续测量**：用户主动开始后，前台服务按时间/距离采样，直到用户停止或达到
   流量上限。信号、位置、时延、吞吐分层采样，避免为了画图把流量烧光。

4G 与 5G 必须分开。同一张 SIM 同一时刻只有一条数据链路，因此两类样本按采样
时刻的服务制式归档，不能把 5G NSA 的吞吐和 LTE 的吞吐混成一个平均值。

Android 公共 API 没有强制锁网入口。客户端提供“引导测量”：跳转系统网络设置，
用户切到目标制式后回到 App，检测到目标制式才开始计时。引导失败时记录失败原因，
不伪造 4G/5G 样本。

地图层包括：

- 运营商：中国移动、中国联通、中国电信、中国广电、全部；
- 制式：LTE、NR NSA、NR SA、5G 合并；
- 指标：综合分、可用性、下行、上行、时延、抖动、丢包、RSRP；
- 时间窗：7/30/90/365 天；
- 视图：平滑热力图与等高线。

公共地图要区分“没有数据”和“有测量但质量差”。没有样本的格网保持透明；有样本但
探测失败的区域使用独立纹理或标记。

## 2. 测量方法

### 2.1 探针目录

测速目标由服务端签发目录，客户端只能使用目录里的 ID，不能填任意 URL。

默认节点按区域与运营商分布：北京、上海、广州、成都、武汉、西安、沈阳。每个节点
提供：

- `GET /probe/v1/ping`：无缓存小响应，测 TCP/TLS/TTFB 与往返时延；
- `GET /probe/v1/down`：固定大小随机字节，测下行吞吐；
- `POST /probe/v1/up`：接收固定大小随机字节并丢弃，测上行吞吐；
- UDP echo：100 个 64 字节包，测真实 UDP 丢包与抖动。

第三方站点只使用固定小文件或 HEAD，不把首页 HTML 当速度基准。所有探针响应带
`Cache-Control: no-store`，下载使用随机内容，避免缓存污染。

### 2.2 指标

每个样本记录：

- 网络：制式、NSA/SA、频段、RSRP、RSRQ、SINR、信号等级、漫游、服务 PLMN；
- 链路：TCP 建连、TLS 握手、TTFB、下行、上行、抖动、UDP 丢包、HTTP 失败率；
- 探针：每个目标独立的结果，失败原因；
- 环境：WGS84 坐标（本地）、H3 res 9、定位精度、移动/静止、VPN、双卡槽；
- 设备：厂商、型号、Android API、App 版本；
- 开销：本次测量实际消耗字节数。

评分在服务端重算，客户端分数只用于即时预览。v1 权重：

```text
score = 100 * (0.30*down + 0.15*up + 0.20*latency
             + 0.10*jitter + 0.15*loss + 0.10*signal)
```

缺失指标按可用权重重新归一。所有指标为 0–1，评分算法带版本号。服务端聚合使用
格网内最新贡献的中位数，按 90 天半衰期做新鲜度衰减。

### 2.3 流量告知

| 模式 | 采样 | 典型消耗 | 默认上限 |
|---|---|---:|---:|
| 快速 | 3 个目标，约 768KB 下行 + 128KB 上行 | 1–2MB | 5MB |
| 标准 | 8 个目标，约 4MB 下行 + 512KB 上行 | 6–10MB | 20MB |
| 深度 | 12 个目标，自适应 6–24MB 下行 | 20–40MB | 60MB |
| 持续省流 | 10s 信号/时延，30s 小文件，10min 吞吐 | 25–40MB/h | 100MB/会话 |
| 持续标准 | 10s 信号/时延，60s 吞吐，5min 复测 | 80–120MB/h | 300MB/会话 |

开始前按当前目录计算预算，通知栏实时显示已用流量，达到上限硬停。公共上传默认关闭，
开启后会产生额外流量；地图瓦片下载也计入告知范围。

## 3. 匿名贡献者与覆盖语义

每个“安装 + SIM 卡”生成一把 ECDSA P-256 密钥，私钥保存于 Android Keystore。
服务端用公钥指纹生成 `contributor_id`，保存公钥、运营商、卡槽、设备型号，不保存
手机号。双卡对应两个贡献者 ID。

手机号只在本地参与 SIM 指纹计算，用于区分卡槽与换卡；原始号码不上传。重装应用会
生成新密钥和新 ID；需要跨重装延续身份时，后续版本提供加密身份备份。

“每个标识符保留一份数据”按地图单位落地：

```text
(contributor_id, h3_r9, carrier, rat) -> 最新一条贡献
```

同一用户在同一格网、运营商、制式下的新测量覆盖旧值。用户在另一个格网的测量不会
删除前一个格网的贡献，否则移动测量无法形成覆盖图。客户端保留完整原始样本，服务端
保留可配置的原始批次用于重算与审计。

公开地图只上传 H3 索引，不上传精确经纬度。默认 res 9，平均约 0.1 平方公里。定位
精度差于 50 米的样本降低权重；公共高倍缩放采用最小样本数约束。

## 4. 服务端

技术栈：Go + PostgreSQL + H3。单个 Go 二进制支持：

- `serve`：HTTP API、静态瓦片、管理接口；
- `worker`：聚合、快照、联邦同步、分区维护；
- `migrate`：数据库迁移；
- `seed`：本地演示数据。

部署使用 Docker Compose：Caddy 终止 TLS，PostgreSQL 存储，服务端读写本地瓦片缓存。
初期不依赖 Redis、对象存储或消息队列。

核心表：

- `contributors`：贡献者公钥与设备信息；
- `observations`：原始批次，按月分区；
- `cell_contributions`：地图源表，主键覆盖；
- `cell_stats`：快照级聚合；
- `map_snapshots`：地图版本；
- `federation_peers`、`federated_contributions`：实例联邦；
- `probe_catalog`：探针目录。

地图快照每 15 分钟生成一次。联邦每小时拉取一次增量。瓦片 URL 带快照版本，避免
客户端拖动地图时图层混剪。

### 4.1 API

```text
POST   /api/v1/contributors
POST   /api/v1/observations
GET    /api/v1/config
GET    /api/v1/map/manifest
GET    /api/v1/map/cells
GET    /api/v1/cells/{h3}
DELETE /api/v1/contributor/self
GET    /federation/v1/snapshot?since=...
GET    /.well-known/signal-map.json
```

上传请求使用 ECDSA P-256 签名，签名原文：

```text
METHOD
PATH_WITH_QUERY
SHA256_HEX_BODY
TIMESTAMP
NONCE
```

时间偏差超过 300 秒或 nonce 重放时拒绝。`obs_id` 幂等；旧时间戳不会覆盖新格网贡献，
但仍保留原始观测。

## 5. 联邦

实例启动时生成 Ed25519 实例密钥，发布实例 ID、公钥、协议版本和端点。联邦只拉不推，
快照带签名。

同 namespace 节点交换格网贡献，携带：

```text
token = HMAC-SHA256(namespace_key, contributor_id | h3 | carrier | rat)
```

令牌以格网为单位，跨格网不可关联；相同贡献者在不同实例产生相同令牌，按时间覆盖。
没有共享 namespace 的开放节点只交换聚合统计，无法精确去重，但地图中位数稳定。

每个实例只导出自己的 origin 数据，不转发已导入数据，避免联邦环。删除贡献以墓碑同步。

## 6. 地图渲染

H3 格网值先做 IDW + 高斯权重插值，再映射到感知均匀的色带。透明度由样本数与新鲜度
控制；无数据保持透明。等高线使用 marching squares，从同一标量场抽取，间隔 20 分，
以 MVT 输出。

低缩放聚合到更粗的 H3 分辨率；中缩放使用 res 9；高缩放保留个人测量图层。底图通过
MapLibre 样式或自托管 PMTiles 提供。数据库统一存 WGS84；如叠加 GCJ-02 底图，只在
渲染层转换。

## 7. Android 客户端

技术栈：Kotlin、Jetpack Compose、Room、DataStore、WorkManager、OkHttp、
kotlinx.serialization、MapLibre。v0 先使用单 `app` 模块和包级分层，采集链路稳定后再拆模块：

```text
:app
:core:model
:core:telephony
:core:location
:core:probe
:core:data
:core:network
:feature:measure
:feature:map
:feature:history
:feature:settings
```

采集状态机：

```text
Idle -> Preflight -> Locating -> Stabilizing
     -> Sampling/Probing -> Finalizing -> UploadQueued -> Idle
```

持续测量使用前台服务。通知栏显示停止按钮、已用流量、当前制式。服务由用户操作启动，
按“移动 20 米或 10 秒”节流。测速中途制式/运营商变化时取消当前吞吐测试并标记
`transition=true`。

权限：

- 必需：精确位置、网络状态、电话状态、通知；
- 可选：读取手机号（用于本地 SIM 指纹，不上传）、后台位置（锁屏持续测量）；
- 国产 ROM 的省电白名单单独引导，不把系统杀进程记为网络失败。

## 8. 路线图

| 阶段 | 内容 |
|---|---|
| M0 | 协议、OpenAPI、数据库迁移、仓库骨架 |
| M1 | 贡献者鉴权、观测入库、内存/PostgreSQL 存储、评分 |
| M2 | 探针目录与探针节点、Android 手动测量、上传 |
| M3 | 持续测量、前台服务、流量上限、上传队列 |
| M4 | H3 聚合、GeoJSON/瓦片地图、Android 地图 UI |
| M5 | 联邦快照、删除与墓碑、部署文档 |
| M6 | 真机矩阵、评分校准、发布流水线 |

首个可运行纵向切片：创建贡献者 → 上传一条 4G 样本 → 服务端按 H3 聚合 →
Android 地图显示一个格网。没有这条链路，先不做高阶 UI。

## 9. 隐私与数据

- 公共 API 只返回聚合数据；原始观测不公开。
- 服务端不存手机号、IMEI、IMSI、通讯录、精确轨迹。
- 支持贡献者签名删除自己的全部贡献，并向联邦节点传播墓碑。
- 自动清理过期原始批次；地图贡献长期保留，除非被覆盖或删除。
- 客户端首启明示采集字段、流量预算、上传开关与删除入口。
- 部署者需在实例页面声明数据许可、隐私说明和联系入口。
