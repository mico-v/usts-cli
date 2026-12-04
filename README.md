# USTS CLI

[![npm version](https://img.shields.io/npm/v/usts-jwgl.svg)](https://www.npmjs.com/package/usts-jwgl)
[![license: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)

`usts` 面向苏州科技大学正方教务系统（`jwgl.usts.edu.cn/jwglxt`）：查询成绩、课表、考试、学籍、空闲教室等，并提供选课阶段查询、默认只读的选课预检和**显式授权的单次选课提交**。

> **Go 主线（2026-12-04）**：`main` 使用 Go 主实现，预发布版本为 `2.0.0-dev.0`。`v*` 标签由 GitHub Actions 构建并发布 npm；预发布进入 `next`，不覆盖 `latest`。请先确认 [Publish 工作流](https://github.com/mico-v/usts-cli/actions/workflows/publish.yml) 成功，再安装对应版本。npm 徽章和注册表的 `latest` 不代表这里的新功能。真实账号当前不在选课期，选课提交尚未完成真实写入验收；不能保证选课成功率。两个官方 PDF 打印接口当前也未通过真实验证，见下方限制。

## 安装与构建

### 从主线源码使用

需要 `go.mod` 指定的 Go 工具链（当前 Go 1.27.4）：

```bash
make build                  # 生成 bin/usts；运行二进制不需要 Node.js
bin/usts --help
bin/usts login
bin/usts scores
```

### npm 安装方式

`npm i -g usts-jwgl@latest` 安装稳定版。Go 预发布在 Publish 工作流成功后通过以下命令安装：

```bash
npm i -g usts-jwgl@next
usts --version
```

新 npm 发布包使用 Node.js 22.12+ 薄启动器执行内置 Go 二进制：支持 Linux/macOS/Windows 的 x64/arm64，启动前验证版本和 SHA256，不下载额外程序、不回退旧版 JavaScript，也不需要 Go 或生产依赖。

源码 checkout 下也可以使用 npm（需要 Node.js 和 Go）：

```bash
npm ci
npm run build               # 构建本机 Go 二进制，不是 dist/
npm start -- --help
```

账号密码登录是纯脚本 RSA，不需要浏览器。配置与会话在用户目录，默认不读取项目目录的 `.env`。请只使用有权操作的账号，遵守学校的选课规则。

## 命令

| 命令 | 说明 |
|------|------|
| `login` / `logout` | 登录 / 清除本地会话 |
| `scores` / `gpa` | 成绩 / 学业成绩概览 |
| `exams` | 考试安排；`--unplanned` 查询未排考 |
| `courses` | 选课学生名单；`--details` 展开 |
| `schedule` / `clsched` | 个人 / 班级课表 |
| `profile` | 基本信息；`--full` / `--section` 查询子页签 |
| `course --id <课程号>` / `bysj` | 课程信息 / 毕设成绩 |
| `lookup --kind <类型>` | 公共字典与级联选项 |
| `academia` / `warning` / `notifications` | 学业情况 / 预警 / 通知 |
| `selected-courses` | 已选课程详情及板块、学分、评教辅助查询 |
| `freeclass` | 空闲教室；支持周次、星期、节次过滤 |
| `plan` | 教学执行计划；`--course` 查询课程明细 |
| `payment` | 缴费记录，**不支付、不生成订单** |
| `minor-schedule` | 微专业 / 辅修 / 二学位课表 |
| `schedule-pdf` / `academia-pdf` | 官方课表 / 成绩总表 PDF（当前真实接口受限） |
| `selection` | 当前选课阶段与板块；`--block-id --page` 分页查询可选教学班 |
| `enroll` | 默认只读预检；`--confirm` 单次提交；`--check` 核对结果 |

命令前加 `usts`（源码构建可用 `bin/usts`）。查询通常支持 `--json`，学期取值为 `-y 2026 -t 3`（3/12/16 对应第一/二/三学期）；`enroll` 不推测学期，必须显式提供。完整选项以 `<命令> --help` 为准。

## 选课：先查询，再预检，最后显式授权

以下 ID 均为占位符，必须替换为当前账号、轮次真实返回的 ID：

```bash
usts selection --json
usts selection --block-id BLOCK_ID --page 1 --json

# 默认只读，检查轮次、权限、课程、余量与冲突，不提交
usts enroll -y 2026 -t 3 --block-id BLOCK_ID --course-id COURSE_ID --class-id CLASS_ID --json

# 只读核对，不会提交
usts enroll -y 2026 -t 3 --block-id BLOCK_ID --course-id COURSE_ID --class-id CLASS_ID --check --json
```

**只有额外增加 `--confirm` 才授权一次真实提交。** 可选 `--wait 30s --interval 3s` 等待余量；等待只轮询只读接口，不循环提交。同一命令进程内的所有 selection/enroll 请求（含重试）至少间隔 3 秒，不通过堆并发绕过限流。

提交前先原子持久化 `submitting` 日志；同账号跨进程串行，提交凭证单次使用且 30 秒过期。成功码仍需已选课程核对；超时、断连或取消不代表服务端回滚。结果未知返回 `ENROLLMENT_UNKNOWN`（退出码 7），持久日志阻止重发，请使用同目标 `--check` 或到网页核对，**不要删除日志强行重试**。

当前只支持普通单教学班流程；权重/志愿、组合教学班、教材、冲突确认等特殊流程会停止并提示网页操作。未实现退课、批量/一键选课、验证码绕过、多账号竞争或高频抢课调度器。

## 网络配置

配置写入用户配置目录的 `.env`，常用 `USTS_USERNAME`、`USTS_PASSWORD`、`USTS_COOKIES`。新增：

- `USTS_HTTP_CONCURRENCY`：1..32，默认 4，限制实际活动请求，包含 HTTP/2 流。
- `USTS_REQUEST_INTERVAL_MS`：0..60000，默认 0；selection/enroll 强制至少 3000。

共享连接池、HTTP/2、context 总预算和有界响应读取已实现。该限速在单进程内共享；跨进程提交由账号锁串行，独立只读进程不共享节流预算，请勿并行启动大量查询。并发上限不是建议请求速率，也不等于学校可承受的并发。测量及边界见 [网络准备审查](docs/go-network-readiness.md)。

## 帮助与安全

```bash
usts help config
usts help session
usts help json
usts help enrollment
usts help download
```

- 除 `enroll --confirm` 外，业务命令不提交教务变更；密码仅用于教务登录。支付、退课、评教与学籍修改仍不实现。
- 会话文件是明文 bearer token，效力等同密码；配置、会话、抓包和下载文件不要提交或公开。Unix 使用私有目录/文件权限；Windows 请保护当前用户状态目录的 ACL。
- 选课日志只保存目标、状态和时间，不保存 Cookie、密码或远端提交表单；`logout` 不会删除防重复提交日志，也不会撤销选课。
- **PDF 限制**：2026-12-04 当前账号的 `schedule-pdf` 未返回有效 PDF，`academia-pdf` 返回 HTTP 404。命令、校验及安全落盘已实现，但真实官方文件生成不能算完成；不以本地伪造 PDF 冒充官方输出。

## 开发与验证

```bash
make check                  # Go vet + 全部 Go 测试
make race                   # 全部 Go race 测试
make bench                  # 仅本地 httptest 网络基准
make vuln                   # Go 漏洞扫描
npm run check               # TS 历史基线 + Go 启动器测试
npm run test:install        # 六平台构建、SHA256/包白名单、离线无 Go 安装冒烟
npm run build:legacy        # 仅历史 TS 对照/浏览器抓包工具需要，不进入发布包
```

TypeScript 保留作迁移基线，正式业务逻辑和 npm 命令入口已走 Go。`npm pack` 的 prepack 会重新构建全部六平台。GitHub Go 独立制品仍通过 `go-v*` tag 工作流生成。npm 发布使用 `v*` tag，具体步骤与故障处理见 [发布流程](docs/releasing.md)。

文档：[Go 架构](docs/go-architecture.md)、[安全基线](docs/security.md)、[CLI 契约](docs/contracts/cli.md)、[选课与发布决策](docs/adr/0009-go-primary-and-enrollment.md)、[验证记录](docs/validation.md)、[历史接口资料](WEB_ARCHITECTURE.md)。

## 许可

[MIT](LICENSE)
