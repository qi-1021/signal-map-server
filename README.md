# 信号地图 · 服务端

[![server-ci](https://github.com/qi-1021/signal-map-server/actions/workflows/ci.yml/badge.svg)](https://github.com/qi-1021/signal-map-server/actions/workflows/ci.yml)

[信号地图](https://github.com/qi-1021/signal-map-android) 的开源服务端。接收 Android
客户端上传的匿名移动网络测量结果，按 H3 格网聚合，输出 4G/5G 与运营商分层的覆盖
GeoJSON / 地图瓦片，并预留多实例联邦同步。

- 项目名：信号地图 / Signal Map
- 客户端仓库：<https://github.com/qi-1021/signal-map-android>
- 完整开发计划：[`docs/PLAN.md`](docs/PLAN.md)
- API 契约：[`spec/openapi.yaml`](spec/openapi.yaml)
- 联邦协议：[`docs/FEDERATION.md`](docs/FEDERATION.md)
- 许可证：AGPL-3.0-or-later

## 当前状态

已经落地第一条纵向链路：

- 匿名贡献者注册：ECDSA P-256 公钥，服务端派生 `sm_...` 贡献者 ID；
- 签名上传：`X-SM-Key / X-SM-Timestamp / X-SM-Nonce / X-SM-Signature`；
- 评分：服务端重算 `score-v1`，客户端分数不参与可信地图；
- 存储：内存开发模式与 PostgreSQL 实现；
- 聚合：`(contributor × H3 × 运营商 × 制式)` 最新值覆盖；
- 地图：`GET /api/v1/map/cells` 输出 GeoJSON FeatureCollection；
- 删除：签名删除贡献者的原始观测与格网贡献；
- 联邦：Ed25519 签名的格网聚合快照，其他实例可定时拉取并合并到地图；
- 探针：ping、下载、上传基础端点；
- OpenAPI、迁移、Docker Compose、CI 骨架。

还没完成：热力/等高线瓦片、联邦精确去重令牌、按月自动分区、真机外场校准。
这些按 [`docs/PLAN.md`](docs/PLAN.md) 的路线图继续。

## 本地运行

没有 PostgreSQL 时会退回内存存储，方便先看 API：

```bash
make run
# 等价于：go run ./cmd/signalmapd serve
```

带 PostgreSQL：

```bash
cp .env.example .env
docker compose -f deploy/docker-compose.yml up -d --build
```

或者本机已有数据库：

```bash
export DATABASE_URL='postgres://signalmap:signalmap@localhost:5432/signalmap?sslmode=disable'
go run ./cmd/signalmapd migrate
go run ./cmd/signalmapd serve
```

健康检查：

```bash
curl -s http://localhost:8080/healthz
```

配置与探针目录：

```bash
curl -s http://localhost:8080/api/v1/config | python3 -m json.tool
```

## 上传约定

注册会把公钥 DER 的 SHA-256 前 16 字节转成 base32，前面加 `sm_`。服务端只保存公钥、
运营商、卡槽和设备型号，不保存手机号。

上传签名原文：

```text
METHOD
PATH_WITH_QUERY
SHA256_HEX_BODY
TIMESTAMP
NONCE
```

签名算法为 `SHA256withECDSA`，ASN.1 DER，base64url 无填充。时间偏差超过 300 秒或
nonce 重放都会拒绝。

格网贡献主键：

```text
(contributor_id, h3_r9, carrier, rat)
```

同一用户在同一格网、同一运营商、同一制式下只保留最新一条地图贡献。原始观测保留在
`observations`，用于重算和审计。

## API

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/healthz` | 健康检查 |
| GET | `/api/v1/config` | 客户端配置、模式预算、探针目录 |
| POST | `/api/v1/contributors` | 注册公钥 |
| POST | `/api/v1/observations` | 签名批量上传 |
| GET | `/api/v1/map/manifest` | 图层清单 |
| GET | `/api/v1/map/cells` | H3 聚合 GeoJSON |
| GET | `/api/v1/cells/{h3}` | 单格网详情 |
| DELETE | `/api/v1/contributor/self` | 签名删除贡献者数据 |
| GET | `/probe/v1/ping` | 时延探针 |
| GET | `/probe/v1/down` | 下载探针 |
| POST | `/probe/v1/up` | 上传探针 |

筛选参数：`carrier=CMCC|CU|CT|CBN|ALL`，`rat=LTE|NR_NSA|NR_SA|NR_ALL|ALL`，
`window=7|30|90|365`，`min_n=1`。

## 联邦

实例首次启动会在数据目录生成 `instance.key`（Ed25519）。也可以在启动前指定：

```bash
export SIGNAL_MAP_INSTANCE_KEY=/data/instance.key
export SIGNAL_MAP_FEDERATION_PEERS=https://peer-a.example.org,https://peer-b.example.org
export SIGNAL_MAP_FEDERATION_INTERVAL=1h
```

`serve` 启动后会立即拉取一次，然后按间隔拉取。也可以手动单次同步：

```bash
./bin/signalmapd federate
```

对端必须设置正确的 `SIGNAL_MAP_PUBLIC_BASE_URL`，否则 `/.well-known/signal-map.json`
里的快照地址会指向错误主机。每次快照响应带 `X-SM-Federation-Signature`，用对端
well-known 中的 Ed25519 公钥验签。

v0 交换的是每格网的聚合统计（n、P50、P10/P90、吞吐、时延、丢包、置信度），
地图把本地与远端按样本数加权合并。跨实例的同一贡献者可能被重复计数；精确去重的
格网令牌方案留到下一阶段。每个实例只导出自己的本地聚合，不转发其他实例的数据。

## 开发

```bash
make test       # go test ./...
make vet        # go vet ./...
make build      # ./bin/signalmapd
make migrate    # 需要 DATABASE_URL
```

项目结构：

```text
cmd/signalmapd/        HTTP 服务与迁移入口
internal/api/          API、签名校验、GeoJSON
internal/auth/         ECDSA、canonical request、nonce
internal/domain/       观测、贡献、聚合类型
internal/geo/          H3 校验与中心点
internal/score/        score-v1
internal/store/        内存与 PostgreSQL 存储、聚合
migrations/            PostgreSQL 迁移
spec/                  OpenAPI
docs/                  计划与协议说明
deploy/                Docker Compose
```

## 数据与隐私

公共接口只返回格网聚合，不返回原始观测和贡献者公钥。客户端上传 H3 索引而非精确
经纬度。服务端不接收手机号、IMEI、IMSI 和通讯录。部署者需要在自己的实例页面声明
隐私说明、数据许可和删除入口；计划中的删除接口会以签名请求删除贡献者数据并同步
联邦墓碑。

## 许可证

代码以 AGPL-3.0-or-later 发布。地图聚合数据计划使用 ODbL-1.0；部署者必须在实例中
保留署名与相同方式共享声明。
