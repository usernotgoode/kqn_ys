# Antigravity 适配与共享多版本同步门禁

## 目标与范围

将工作区从 Codex 平滑适配至 Antigravity，明确 `shared/` 共享代码三类边界（公共系统设置、具体 RS-485 连接规则与厂家协议、前端触屏组件），补齐多版本同步校验及 Git 忽略规则，并建立当前双棚 `0.1.21`、空气能 `0.1.8` 本地版本基线。

## 结果

- `shared/prepare.py` 的 `--check` 新增 `shared/frontend`、`shared/backend/src` 源码与已打包 `vendor/` 逐文件字节一致性检查，以及 `shared/installer/v1/` 与两产品 `scripts/` 中 `ihmeng-core` wheel 版本号一致性检查；新增 `shared/backend/tests/test_prepare_sync.py`（5 项单测），并同步说明至 [共享代码](../../共享代码.md#修改和升级)。
- 移除冲突的英文模板技能 `agent-md-refactor` 及 Codex 专用 `agents/openai.yaml`；升级 `device-protocol`、`project-docs`、`project-handoff` 的 frontmatter 触发描述；新增 `.agents/rules/shared-sync.md` 按需规则与 `.agents/hooks.json`（`PreToolUse` 保护现场 SSH、固定测试端口、`temp/` 与外部参考目录；`Stop` 自动执行双产品公共包同步检查）。
- 双棚 `.gitignore` 补齐 `!scripts/release-key.pem` 验签公钥放行，根 `.gitignore` 忽略 `/temp/` 与 `/贺国仲双棚参考/`，同步更新 [Git管理](../../公共/Git管理.md) 与 [开发与验证命令](../../公共/开发与验证命令.md)。
- 核查拟纳入清单无 `.env`、私钥、数据库或外部参考目录后，在本地完成当前源码基线 Git 提交（未推送远端）。

## 验证

- `python shared/prepare.py --check` 与 `python shared/prepare.py --check-installed`：双棚、空气能均通过（前端 `0.2.9`，后端 `0.4.11`）。
- 双产品各自安装环境运行 `shared/backend/tests`：各 23 项通过；宿主脚本单测：双棚 84 项、空气能 9 项通过。
- `.agents/hooks/workspace_guard.py` 契约演练 7 项通过；71 份现行文档及 `.agents` 相对链接与 frontmatter 检查通过；`git check-ignore` 6 项断言及 `git status -uall` 敏感文件筛查通过。

## 未完成与下一步

- 未触碰业务控制代码、线上镜像与远端 Git 仓库。
- 下一步按具体业务请求推进两系统现场升级验收或设备协议接入；是否推送远端由用户决定。
