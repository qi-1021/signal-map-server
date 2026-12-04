# 联邦协议 v0

v0 的目标是让多个自建实例互相补充地图数据，不共享原始轨迹，也不要求中心注册表。

## 实例身份

实例首次启动时在 `SIGNAL_MAP_INSTANCE_KEY` 指定的路径生成 Ed25519 私钥。私钥只
留在实例本地；公钥通过 `/.well-known/signal-map.json` 发布。

```json
{
  "protocol": "signal-map/federation/1",
  "instance_id": "sm-hz-01",
  "public_key": "base64url(32-byte-ed25519-public-key)",
  "base_url": "https://signal.example.org",
  "snapshot_url": "https://signal.example.org/federation/v1/aggregates",
  "capabilities": {
    "aggregate_snapshot": true,
    "token_snapshot": false
  }
}
```

`SIGNAL_MAP_PUBLIC_BASE_URL` 必须设置正确，否则 `snapshot_url` 会指向错误主机。

## 拉取

```http
GET /federation/v1/aggregates?window=90
Accept-Encoding: gzip
```

响应是 JSON，签名放在头里：

```http
X-SM-Federation-Signature: base64url(ed25519-signature)
```

签名对象是响应 body 的原始字节，不重新序列化。拉取方先从对端 well-known 获取公钥，
再验证签名，最后校验 `snapshot.instance_id` 与 well-known 一致。

```json
{
  "protocol": "signal-map/federation/1",
  "instance_id": "sm-hz-01",
  "generated_at": "2026-12-04T12:00:00Z",
  "window_days": 90,
  "cells": [
    {
      "h3": "8928308280fffff",
      "carrier": "CMCC",
      "rat": "LTE",
      "lat": 37.7,
      "lng": -122.4,
      "n": 12,
      "contributor_n": 12,
      "score": 68.2,
      "score_p10": 42.0,
      "score_p90": 86.0,
      "down_mbps": 24.5,
      "up_mbps": 6.2,
      "latency_ms": 45.0,
      "jitter_ms": 7.3,
      "loss_pct": 0.8,
      "rsrp_dbm": -96,
      "confidence": 0.8,
      "last_captured_at": "2026-12-04T11:55:00Z"
    }
  ]
}
```

每个实例只导出自己的本地贡献，不导出从其他实例拉取的数据，避免联邦环。

## 合并

v0 把本地聚合和远端聚合按格网、运营商、制式合并，指标按样本数 `n` 加权。中位数、
P10/P90 和置信度也是近似加权。这个方案的代价是：同一个贡献者如果同时上传到两个
实例，可能被计两次。

需要精确去重的部署可以进入 v1 方案：所有节点共享 federation namespace key，交换
格网贡献令牌：

```text
token = HMAC-SHA256(namespace_key, contributor_id | h3 | carrier | rat)
```

令牌按格网隔离，不暴露贡献者 ID，也不组成完整轨迹。v0 的 OpenAPI 和存储表已经给
这个方向留了 `token_snapshot` 能力位。

## 调度

`serve` 启动后立即同步一次，之后按 `SIGNAL_MAP_FEDERATION_INTERVAL` 循环。手动同步：

```bash
./bin/signalmapd federate
```

失败的对端不会清空已有数据；成功返回空快照才会清空该 origin 的旧聚合。
