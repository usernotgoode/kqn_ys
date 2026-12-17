---
name: 双棚养生系统触摸界面
description: 1200×800无实体键盘控制屏的现有界面规范
colors:
  brand-green: "#7eb328"
  blue: "#1850a8"
  blue-ink: "#14366e"
  header: "#ffffff"
  navy: "#1d2e44"
  muted: "#5a6d85"
  line: "#dbe4f0"
  selection: "#e9f1fd"
  background: "#eef3f9"
  surface: "#ffffff"
  success: "#0d7a49"
  danger: "#c4283b"
  temperature: "#c24a27"
  humidity: "#1264ac"
  flow: "#0e7490"
typography:
  body:
    fontFamily: '"Noto Sans CJK SC", "Microsoft YaHei", "PingFang SC", sans-serif'
    fontSize: "16px"
  title:
    fontSize: "20px"
    fontWeight: 700
  label:
    fontSize: "14px"
  key:
    fontSize: "22px"
    fontWeight: 600
rounded:
  control: "8px"
  surface: "12px"
  dialog: "16px"
spacing:
  field-gap: "8px"
  section-gap: "12px"
  panel-padding: "16px"
  dialog-padding: "24px"
components:
  button-primary:
    backgroundColor: "{colors.blue}"
    textColor: "{colors.surface}"
    rounded: "{rounded.control}"
    padding: "0 16px"
  button-primary-hover:
    backgroundColor: "{colors.blue-ink}"
  button-secondary:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.blue-ink}"
    rounded: "{rounded.control}"
    padding: "0 16px"
  input:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.navy}"
    rounded: "{rounded.control}"
    padding: "8px 10px"
  navigation-active:
    backgroundColor: "{colors.selection}"
    textColor: "{colors.blue-ink}"
    rounded: "{rounded.control}"
  data-surface:
    backgroundColor: "{colors.surface}"
    rounded: "{rounded.surface}"
  status-online:
    textColor: "{colors.success}"
  keyboard-key:
    backgroundColor: "{colors.surface}"
    rounded: "{rounded.control}"
    height: "54px"
    typography: "{typography.key}"
---

# 双棚界面设计系统

适用产品：双棚养生系统。性质：领域说明。有效性：现行。整理：2026-11-05；原验证日期和范围保持不变。

适用产品：双棚养生系统。性质：视觉token与组件基础。有效性：现行。更新：2026-12-06。前置YAML对齐公共包 `@ihmeng/touch-ui 0.2.12` 全局token。页面行为与固定尺寸只在[触摸界面](触摸界面.md)维护。

品牌蓝为主操作，深蓝为强调文字，Logo绿少量点缀；白顶栏、浅蓝灰工作区与白内容面。温度橙红、湿度蓝、流量青、正常绿、故障红按业务语义使用，状态保留必要文字，不能仅靠颜色。

使用本地系统中文字体，无远程字体依赖。正文16px、关键读数tabular-nums；弹窗、键盘和历史密集表使用各自已定义尺寸，不能将局部字号当全局标准。

控件、工作面和弹窗采用前置圆角、间距及颜色token。日常分组使用细边线和背景，阴影主要用于遮罩弹窗、提示和选中层级；透明Logo保持对比度。支持减少动态效果偏好。

普通选择使用原生select，数字/文字沿用对应触摸输入；交互、禁用态、错误与确认按产品正文。禁止开发标记、假反馈、重复标题和无操作价值的说明，遵守[正式文案](../../../公共/正式界面文案.md)。

双棚设计参数见[设计配置](.impeccable/design.json)。历史版式及修订过程见[原设计快照](../../../历史归档/2026-11-05-整理前文档.zip)。
