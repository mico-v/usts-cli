# Go 主线与 npm 发布

`main` 是默认分支和 Go 主实现。历史 TypeScript 保留作测试基线，不进入 npm 发布包。发布只通过 GitHub Actions，不在开发机执行 `npm publish`。

## 版本与渠道

- `package.json`、`package-lock.json` 和 `cmd/usts/main.go` 的开发版本保持一致；发布构建用 package.json 版本注入 Go。
- 推送 `v<package.json版本>` 触发 `.github/workflows/publish.yml`，标签必须与版本严格一致。
- 带 `-` 的预发布版本自动使用 npm `next`；稳定版使用 `latest`。目前 Go 主线使用 `2.0.0-dev.0`，不直接替换历史稳定版。
- 独立 Go GitHub Release 继续使用 `go-v*` 标签，与 npm 发布相互独立。不要移动已经发布的标签，npm 版本不可覆盖。

## 发布步骤

1. 确认版本在 npm 未发布，工作区无个人信息、凭证或抓包。
2. 在本地运行 `make check`、`make race`、`make vuln`、`npm run check`、`npm run test:install`。
3. 将提交推送到 `main`，等待该提交的 CI 全部通过。不要强推或跳过失败门禁。
4. 为该提交创建并推送匹配版本的 `v*` 标签，等待 Publish 工作流。
5. 核对 `npm view usts-jwgl dist-tags --json` 和已发布版本；在临时目录安装明确版本，检查 `usts --version`、`usts --help`。这些检查不应触发真实教务变更。

工作流使用 go.mod 工具链与 Node 22，升级 npm 11 以使用 OIDC；执行 Go 测试/race/漏洞扫描、TS 历史基线、启动器测试和六平台实际打包安装检查。发布包只有薄启动器、六平台二进制、版本/SHA256 清单、README、LICENSE 和 package.json；无生产依赖、安装下载或 TypeScript 回退。

## npm Trusted Publisher 配置

在 npm 的 `usts-jwgl` 包设置中配置 GitHub Actions Trusted Publisher：

- Organization or user：`mico-v`
- Repository：`usts-cli`
- Workflow filename：`publish.yml`
- Environment name：留空

工作流只申请 `contents: read` 与发布作业的 `id-token: write`，不使用长期 NPM_TOKEN。缺少上述配置时，推送代码和 CI 成功不等于 npm 已发布；需由 npm 包管理员完成配置后重跑失败工作流。不要在日志或仓库写入 npm token。

## 失败与补救

- 构建/测试失败：修复后重新运行完整门禁，尚未创建标签时再打标签；已推送标签不要重写。
- OIDC/权限失败：核对 npm Trusted Publisher 的仓库、工作流文件名和环境名，再重跑原工作流。
- 网络失败或返回不明：先查 npm 版本是否已经存在，确认未发布后再重跑，避免把“版本已存在”当成需要覆盖。
- 手动 `workflow_dispatch` 仅作补救，应选择通过 CI 的主线版本；不会绕过检查或版本不可覆盖限制。

真实选课写入和两个官方 PDF 的限制仍见 README、验证记录与选课决策文档。发布成功不意味着这些外部能力通过验收。
