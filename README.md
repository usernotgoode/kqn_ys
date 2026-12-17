# 艾环梦 Linux 客户端应用程序（Go 单文件重构版）

针对工业控制屏（Ubuntu 22.04 ARM64 裁剪内核、1200×800 触摸界面、RS-485 总线控制）的全新轻量化重构工程。

## 核心架构升级

1. **去 Docker / 去 Nginx 单文件交付**：使用纯 Go（`CGO_ENABLED=0`）编写后端与 RS-485 调度内核，通过 `embed.FS` 将构建后的 Vue 3 触屏前端静态文件直接编译进**单一 Linux ARM64 可执行文件**（安装包体积从 `300MB+` 降至 `<10MB`），由系统原生 `systemd` 直接守护运行。
2. **统一 Monorepo 零同步差错**：前端通过 `pnpm-workspace.yaml` 直接引用 `web/shared`（`@ihmeng/touch-ui`），后端通过单一 `go.mod` 共享 `internal/core`、`internal/serialbus` 与 `internal/protocols`（13 个厂家协议驱动），一次修改同时编译出 `air-energy`（空气能控制系统）与 `dual-shed`（双棚养生系统）。
3. **A/B 软链接原子切换与防变砖回滚**：屏端安装于 `/opt/ihmeng/<product>/`，新版本独立写入 `bin/<product>-<version>` 并原子切换 `current` 软链接，重启耗时 ~1 秒；健康自检失败自动回退上一版本。
4. **现场透明诊断与串口实时抓包**：唯一串口总线内置环形报文抓包缓冲（`/api/debug/wiretap`），支持实时查看 RS-485 原始收发十六进制帧（TX/RX）、响应耗时与异常原因，彻底解决现场黑盒调试痛点。

## 目录结构

```text
.
├── cmd/
│   ├── air-energy/         # 空气能控制系统单文件主入口（默认 127.0.0.1:8082）
│   └── dual-shed/          # 双棚养生系统单文件主入口（默认 127.0.0.1:8080）
├── internal/
│   ├── core/               # 公共认证/Session/CSRF、SQLite WAL、文件锁、长轮询状态同步、运行日志与自更新
│   ├── serialbus/          # RS-485 有界传输、0.2s/1.0s/30s 三档调度器、串口枚举与报文抓包钩子
│   ├── protocols/          # 13 个厂家协议驱动（温湿度、球阀、流量计、继电器、变频器、LED 显示屏等）
│   ├── air/                # 空气能三水箱控制、2分钟补水防抖、1号箱低液位联锁及 HTTP API
│   └── dual/               # 双棚高低温三阶段控温、四限位移动喷淋、全局急停、MQTT 上传及 HTTP API
├── web/
│   ├── shared/             # @ihmeng/touch-ui 公共触屏组件库与软键盘
│   ├── air-energy/         # 空气能 Vue 3 1200×800 触屏前端
│   └── dual-shed/          # 双棚 Vue 3 1200×800 触屏前端
├── deploy/                 # systemd 服务单元模板与 SSH 一键交叉编译部署脚本
└── docs/                   # 完整项目中文文档与厂家设备协议正文
```

## 构建与部署命令

```powershell
# 1. 构建两套系统的前端静态资源并同步到 Go embed 目录
python deploy/build.py --target linux-arm64

# 2. 本地 Windows 隔离模式构建与自测
python deploy/build.py --target windows-amd64

# 3. 一键交叉编译并通过 SSH 秒级部署至现场/局域网 Linux 控制屏
python deploy/deploy_ssh.py --product air --host root@192.168.31.215
python deploy/deploy_ssh.py --product dual --host root@192.168.31.215
```
