# 本机WSL与Docker构建环境安装

## 目标与范围

用户授权安装本机WSL，并准备在本机完成Docker镜像构建；需要用户协助时明确告知。本轮为Windows构建环境安装与验证，不因历史发布任务自动连接220、部署设备或推送仓库，不改产品业务代码和运行数据。

## 安装前证据

Windows 11企业版26200，AMD64/i5-12400F、约16GB内存；BIOS虚拟化/SLAT已开启，HypervisorPresent=false。2026-11-06检查未安装WSL，无Docker CLI或标准Docker Desktop安装。C盘约15.7GiB、D盘约236GiB可用，计划将Docker安装与镜像数据放D盘。

## 安装与恢复

已核对微软WSL和Docker官方安装说明，管理员辅助脚本与输出仅存根`.local/container-setup/`。首次`wsl --install --no-distribution --web-download`返回HTTP403，没有安装成功；改从微软官方GitHub发布页获取稳定WSL3.0.3 x64 MSI，要求核对官方SHA256及微软签名。官方Docker Windows安装包一并下载、签名校验后执行，目标为`D:\Docker\Docker`、镜像数据`D:\Docker\wsl`。

Windows UAC启用组件已完成：VirtualMachinePlatform和Microsoft-Windows-Subsystem-Linux均Enabled，管理员结果明确RestartNeeded=true，尚未重启。官方分段下载完成，逐段验证206/范围/长度；WSL SHA256与微软发布值一致，两个安装包数字签名均Valid（Microsoft Corporation、Docker Inc）。

WSL MSI安装返回0，`wsl --version`确认3.0.3.0/内核6.18.54.1-1，`wsl --status`默认版本2；HypervisorPresent仍false，重启前提示WSL2无法启动。WSL不附加Ubuntu。

Docker Desktop 4.98.0（安装包4.98.0.245422）安装返回0，安装位置`D:\Docker\Docker`，安装参数指定WSL2后端、禁用Windows容器集成、WSL数据根`D:\Docker\wsl`；没有代替用户接受首次启动服务协议。实际命令已验证：Docker CLI29.9.2、Compose5.6.1、Buildx0.38.1。机器PATH已含`D:\Docker\Docker\resources\bin`；当前旧进程必要时用绝对路径。两个安装包签名有效，WSL摘要与微软官方一致；完整摘要保存在`.local/container-setup/download-result.json`。

管理员安装结果`container-install-result.json`为finished，WSL/Docker退出码均0，restartRequired=true、rebootPending=true，尚未重启。Docker引擎、WSL磁盘实际位置和本机/ARM64构建均未验收，不能宣称可打包或已推送。此时C盘约12.5GiB、D盘约231.4GiB可用，临时安装包/分段/日志留在D盘根`.local/container-setup/`。

用户已于2026-11-06重启并明确要求继续；本次恢复核实开机时间17:23:33（Asia/Shanghai）、HypervisorPresent=true，WSL3.0.3/默认版本2正常。使用`docker desktop start --timeout 45`启动本机Docker，无需再次重启。仅查看欢迎窗口，没有操作登录/认证、订阅或隐私选项。

## 验证结果

- 本机上下文`desktop-linux`端点为`npipe:////./pipe/dockerDesktopLinuxEngine`，引擎29.9.2/Linux/x86_64、内核6.18.54.1-microsoft-standard-WSL2正常；`docker-desktop`发行版Running/WSL2。Buildx本机docker驱动、BuildKit0.34.0运行，支持linux/amd64与linux/arm64等平台，没有使用远程节点。
- 实际磁盘位于`D:\Docker\wsl\disk\docker_data.vhdx`和`D:\Docker\wsl\main\ext4.vhdx`，与安装指定位置一致。
- 独立测试上下文为根`.local/container-setup/build-smoke/`，基于Alpine3.22，在一次Buildx构建中生成并载入AMD64/ARM64两种镜像，构建步骤实际执行`uname -m`并断言对应架构，构建通过。
- 本地测试镜像`ihmeng-local-build-check:20261106`分别以两种平台运行；禁网络、只读根文件系统、移除能力、不挂载项目或设备，实际运行与构建记录分别为`x86_64`和`aarch64`，镜像平台检查通过。临时容器自动退出并移除，没有遗留运行容器。
- 构建日志、元数据和运行JSON位于上述测试目录，测试镜像索引摘要`sha256:b0a7b92c24b7cb7136420d57f26f3df143f8414173c27697f0fab92d82cfbff3`。这是环境验证，不是产品镜像验收。

本任务环境安装与双架构验证完成。本机可以继续构建双棚项目；项目正式镜像尚未构建/推送，版本与仓库目标按后续发布请求处理。产品代码、配置和运行数据未改，未访问现场SSH、串口或远程Docker，没有设置本任务自动续跑。

依据：[微软WSL命令](https://learn.microsoft.com/en-us/windows/wsl/basic-commands)、[Docker Windows安装](https://docs.docker.com/desktop/setup/install/windows-install/)、[Docker WSL2后端](https://docs.docker.com/desktop/features/wsl/)。
