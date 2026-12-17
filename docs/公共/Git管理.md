# Git管理

仓库根为整个产品工作区，根 `.gitignore` 覆盖各产品的实际 `.env` 文件、私钥、数据库、设备数据、依赖、构建、`out/` 安装包、本机 `.local/` 验证文件，以及用户管理的 `/temp/` 和外部参考目录（如 `/old_ref/`、`/贺国仲双棚参考/`）。`.env*.example`、两产品宿主发布包验签公钥 `scripts/release-key.pem`、源码、迁移、依赖锁与公共 `docs/` 原件纳入版本管理。

旧代码与外部参考目录保留忽略规则，防止历史配置、数据库及凭证误入 Git。单棚养生系统是空目录，Git 不保存空目录；重新检出时按需创建，不能添加占位源码冒充开发。

提交前在工作区根运行 `git status --short`、`git status --short --untracked-files=all` 查看拟纳入文件，并运行 `python shared/prepare.py --check` 确认双产品公共包同步；可用 `git check-ignore -v 路径` 确认某文件是否被忽略。实际凭证不要写入示例、文档或源码。已跟踪文件不受 `.gitignore` 保护，后续若误跟踪应单独从索引移除，不直接删除本地环境。
