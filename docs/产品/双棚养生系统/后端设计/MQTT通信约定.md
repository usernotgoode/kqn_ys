# 双棚养生系统 MQTT 上传格式

## JSON 示例

[完整 JSON 文件](双棚遥测上传.json)

```json
{
  "device_id": "CURING-001",
  "time": "2026-11-17 11:00:00",
  "authority": "local",
  "front": {
    "mode": "auto",
    "stage": "holding",
    "cycle": {
      "id": "931b8f9a-77e4-486e-8583-62e3ca8aba01",
      "status": "running",
      "beam_id": "L-028",
      "trolley_number": 3,
      "started_at": "2026-11-17 09:00:00",
      "finished_at": null,
      "elapsed_seconds": 7200
    },
    "th": [[1, 52.4, 94.2], [1, 51.6, 93.8], [0, null, null]],
    "valve": [1, 19.0],
    "flow": [1, 2.6],
    "water": [1, true],
    "atomizers": [[1, true], [1, false]]
  },
  "rear": {
    "mode": "auto",
    "stage": "idle",
    "cycle": {
      "id": "dddf52cc-0827-4d32-b8c2-d4aac3bd9d02",
      "status": "stopped",
      "beam_id": "L-019",
      "trolley_number": 2,
      "started_at": "2026-11-17 10:30:00",
      "finished_at": "2026-11-17 11:00:00",
      "elapsed_seconds": 1800
    },
    "th": [[1, 26.3, 83.8], [2, null, null], [0, null, null]],
    "water": [1, false],
    "limits": [[1, false], [1, false], [1, false], [1, true]],
    "vfds": [[1, 0.0, false], [1, 0.0, null]]
  }
}
```

## 字段定义

| 字段 | 类型或固定顺序 | 含义与取值 |
|---|---|---|
| `device_id` | 字符串 | 控制柜编码。 |
| `time` | 日期时间字符串 | 快照时刻。所有时间均为北京时间（UTC+8），格式为 `YYYY-MM-DD HH:mm:ss`。 |
| `authority` | 枚举 | 整柜控制权：`local` 本地，`remote` 远程。 |
| `front`、`rear` | 对象 | 分别为高温前棚、低温后棚。下文用 `*` 表示两棚均有的字段。 |
| `*.mode` | 枚举 | `auto` 自动，`manual` 手动。 |
| `front.stage` | 枚举 | `idle` 待机，`heating` 升温，`holding` 恒温，`cooling` 降温。取当前养生任务的工艺阶段；无法确认时省略本字段。 |
| `rear.stage` | 枚举 | `idle` 待机，`spraying` 喷淋中。按喷淋养生循环报告，循环内的行走、到端停留均属喷淋中；阀的通断另见 `rear.water`。无法确认时省略本字段。 |
| `*.cycle` | 对象或 null | 本棚本轮养生记录。结束时同一 Topic 发送含本轮结果的快照，随后空闲快照填 `null`。 |
| `*.cycle.id` | UUID 字符串 | 本轮养生任务编号，从启动到结束保持一致。 |
| `*.cycle.status` | 枚举 | `running` 运行中，`completed` 正常完成，`stopped` 被停止。只发送与任务记录相符的上述值，其他情况省略本字段。 |
| `*.cycle.beam_id` | 字符串或 null | 本轮启动时绑定的梁号，未绑定填 `null`。 |
| `*.cycle.trolley_number` | 整数或 null | 本轮启动时绑定的台车号，取 `1` 至 `8`，未绑定填 `null`。 |
| `*.cycle.started_at`、`*.cycle.finished_at` | 日期时间字符串 | 分别为本轮启动、结束时刻，格式同 `time`。运行中 `finished_at` 为 `null`。 |
| `*.cycle.elapsed_seconds` | 非负数 | 本轮任务累计运行秒数。 |
| 各设备数组首位 | 状态码 | `0` 离线或采样过期，`1` 有近期有效通信或采样，`2` 停用，`3` 未知。设备位置固定；缺失或失效的读数填 `null`，有效的 `0`、`false` 原样上传。 |
| `*.th` | 3 × [状态, 温度, 湿度] | 温湿度传感器按第 1、2、3 组排列。温度单位 ℃，相对湿度单位 %RH。 |
| `front.valve` | [状态, 实际开度] | 电动球阀位置回读，单位 %，范围 0–100。 |
| `front.flow` | [状态, 瞬时流量] | 流量计读数，单位 m³/h。 |
| `rear.valve`、`rear.flow` | [状态, 实际开度]、[状态, 瞬时流量] | 采样包含低温棚选装阀表时提供。单位依次为 %、m³/h，无有效读数填 `null`。 |
| `*.water`、`front.atomizers` | 单组或 2 × [状态, 设备通断反馈] | 两棚各一只电磁阀；前棚雾化器按 1、2 排列。从设备绑定通道读取：`true` 输出已接通，`false` 已断开，`null` 未知。反馈范围仅为电气通断。 |
| `rear.limits` | 4 × [状态, 是否触发] | 依次为终点减速、终点停止、起点减速、起点停止。输入 `true` 触发，`false` 未触发，`null` 未知。 |
| `rear.vfds` | 2 × [状态, 输出频率, 运行位] | 变频器按 1、2 排列。输出频率读自 P002，单位 Hz。驱动在停止监测时读取运行位：`true` 运行，`false` 停止；未读到有效位填 `null`。 |
