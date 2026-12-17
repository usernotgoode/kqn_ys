# 空气能控制系统 MQTT 上传格式

## 传输约定

- **传输方向**：控制屏单向上传实时状态快照（不通过 MQTT 接收下行控制指令）。
- **编码与协议**：UTF-8 编码 JSON 字符串（不含 `NaN` / `Infinity`），`QoS = 0`，`retain = false`。
- **默认 Topic**：`sxyf/air_energy`（可在屏端“上传管理”页面按现场需要配置服务器地址、Topic、账号密码及发送间隔秒数，默认 `60` 秒）。
- **发送策略**：仅在控制服务健康且存在近期（5 秒内）有效设备采样时按周期发送；断线期间不缓存、重连后不补传历史旧快照。

## JSON 示例

[完整 JSON 文件](空气能遥测上传.json)

```json
{
  "device_id": "air-ca1c95016a85",
  "time": "2026-12-10 11:30:00",
  "tanks": [
    {
      "tank_id": 1,
      "thresholds": {
        "low": 0.2,
        "mid": 1.0,
        "high": 1.5,
        "delay_minutes": 5
      },
      "modes": {
        "valve": "auto",
        "device": "auto"
      },
      "temperature": [1, 49.27],
      "level": [1, 1.7],
      "valve": [1, false],
      "device": [1, false]
    },
    {
      "tank_id": 2,
      "thresholds": {
        "low": 0.2,
        "mid": 1.0,
        "high": 1.5,
        "delay_minutes": 5
      },
      "modes": {
        "valve": "auto",
        "device": "auto"
      },
      "temperature": [2, null],
      "level": [1, 0.8],
      "valve": [1, false],
      "device": [2, null]
    },
    {
      "tank_id": 3,
      "thresholds": {
        "low": 0.2,
        "mid": 1.0,
        "high": 1.5,
        "delay_minutes": 5
      },
      "modes": {
        "valve": "auto",
        "device": "auto"
      },
      "temperature": [2, null],
      "level": [1, 0.7],
      "valve": [1, false],
      "device": [2, null]
    }
  ],
  "standby_pumps": {
    "heat_source": [2, null],
    "hot_water": [2, null]
  }
}
```

## 字段定义

| 字段 | 类型或固定顺序 | 含义与取值 |
|---|---|---|
| `device_id` | 字符串 | 控制柜编码（对应屏端“系统设置 → 设备信息”中的设备编号，可手输修改）。 |
| `time` | 日期时间字符串 | 快照采集时刻。固定为北京时间（UTC+8），格式 `YYYY-MM-DD HH:mm:ss`。 |
| `tanks` | 长度固定为 3 的数组 | 按 `1号水箱`、`2号水箱`、`3号水箱` 固定顺序排列。 |
| `tanks[].tank_id` | 整数 | 水箱编号，固定为 `1`、`2`、`3`。 |
| `tanks[].thresholds` | 对象 | 本水箱当前生效的水位控制参数：`low` 低水位（米，默认 `0.2`）、`mid` 中水位（米，默认 `1.0`）、`high` 高水位（米，默认 `1.5`）、`delay_minutes` 持续确认时间（整数分钟，新装默认 `2`）。 |
| `tanks[].modes` | 对象 | 本水箱两路受控设备的运行模式：`valve` 为补水阀模式（`"auto"` 或 `"manual"`）；`device` 为关联设备运行模式（1/3 号水箱循环泵固定为 `"manual"`，2 号水箱净水器固定为 `"auto"` 同步联动）。 |
| 各设备数组首位 | 状态码（整数） | 与双棚养生系统保持一致：`0` 离线或采样过期（>5 秒无有效响应），`1` 在线且有近期有效通信/反馈，`2` 停用（未启用），`3` 未知。缺失或失效读数填 `null`；有效的 `0`、`false` 原样上传。 |
| `tanks[].temperature` | `[状态, 温度]` | 本水箱温度计读数，单位 `℃`（最多保留 3 位小数）。依次对应 `1/2/3 号水箱温度计`。 |
| `tanks[].level` | `[状态, 水位]` | 本水箱规范化液位高度，单位 `m`，有效范围 `0.0 ~ 2.0`（柜端已将仪表 `cm`、`mm` 或 `MPa` 统一换算为米，最多保留 3 位小数；超出 `0~2m` 或单位不可换算时值填 `null`）。依次对应 `1/2/3 号水箱液位压力传感器`。 |
| `tanks[].valve` | `[状态, 开关反馈]` | 本水箱补水电磁阀实际电气通断反馈（由所绑定的 485 继电器线圈实时回读）：`true` 开启，`false` 关闭，`null` 未知。依次对应 `1/2/3 号水箱补水阀`。 |
| `tanks[].device` | `[状态, 运行反馈]` | 本水箱主控关联设备实际电气通断反馈：`true` 运行，`false` 停止，`null` 未知。按水箱固定对应：<br>• `1号水箱`：**热源循环泵（主）**<br>• `2号水箱`：**净水器**<br>• `3号水箱`：**热水循环泵（主）** |
| `standby_pumps` | 对象 | 备用循环泵电气通断反馈（预留备用回路，平时未启用时为 `[2, null]`）。 |
| `standby_pumps.heat_source` | `[状态, 运行反馈]` | **热源循环泵（备）**：`true` 运行，`false` 停止，`null` 未知。 |
| `standby_pumps.hot_water` | `[状态, 运行反馈]` | **热水循环泵（备）**：`true` 运行，`false` 停止，`null` 未知。 |
