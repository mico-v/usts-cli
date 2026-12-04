# Go 重写验证记录

验证日期：2026-11-12
分支：`rewrite/go`

## 本地验证

- `make check`：通过
- `go test -race ./...`：通过
- `govulncheck ./...`：无已知可达漏洞（Go 1.27.4；修复 `GO-2026-6859`）
- `npm run check`：通过，原 TypeScript 191 项测试全部通过
- Windows amd64 交叉编译：通过
- macOS arm64 交叉编译：通过
- `git diff --check`：通过
- 无会话、参数错误、JSON 错误信封、非 TTY 交互拒绝、帮助与登出幂等路径：通过

## 真实只读回归

使用当前用户配置与本地会话，按约 3 秒间隔请求真实正方接口。记录只保留状态和条数，不包含个人字段值。

| 模块 | 结果 |
|---|---|
| `profile` | 成功，11 个稳定字段；字段存在性与 TypeScript 版一致 |
| `scores` | 成功，当前学期 3 条 |
| `scores -y 2025` | 成功，全年 32 条 |
| `scores --kcxzdm 01` | 成功，合法空结果 |
| `exams` | 成功，1 条 |
| `courses` | 成功，14 条 |
| `schedule` | 成功，16 条 |
| `gpa` | 成功；结构化字段存在性与 TypeScript 版一致 |
| `notifications` | 成功，11 条 |
| `academia` | 成功，57 个分类 |
| `academia --category 思想政治类` | 成功，8 门课程 |
| `selected-courses` | 成功，14 条 |
| `freeclass` | 成功，947 间场地 |
| `freeclass --week 3 --weekday 3 --section 5-6` | 成功，865 间场地 |
| `warning` | 成功，无预警，2 条页面结论 |
| `plan` | 成功，1 条执行计划 |
| `plan --course` | 成功，99 门课程 |
| `payment` | 成功，合法空结果 |
| `minor-schedule` | 成功，合法空结果 |
| `minor-schedule --kind 辅修` | 成功，合法空结果 |
| `clsched` 交互级联 | 成功找到真实班级并完成查询 |
| `clsched` 非交互参数 | 成功；该班级当前学期为空课表，TypeScript 版结果一致 |
| `login` 会话复用 | 成功 |
| 隔离状态目录下 `logout` | 成功，会话文件被删除，未影响真实会话 |
| 交互式主菜单 | 方向键、首尾循环、数字键跳选、Ctrl+P、PageDown、End、滚动视口、Ctrl+C 终端恢复均通过 PTY 验证 |
| 查询菜单滚动 | 8 行终端下正确显示上下滚动提示，Ctrl+C 干净退出 |
| 完整交互查询链路 | 主菜单进入查询、滚动选择成绩、完成四个滚动表单、真实查询 3 门课程并返回菜单 |
| `profile --full` | 成功，30 个稳定字段 |
| `profile --section classes` | 成功，1 条班级记录 |
| `profile --section selection-status` | 成功，状态码 1 |
| `scores --templates` | 成功，7 个分项模板 |
| `scores --detail` | 成功；交互选择 3 条成绩中的 1 条，返回 1 个表格、1 行成绩分项 |
| `exams --unplanned` | 成功，5 条 |
| `courses --details` | 成功，14 条且学生字段非空 |
| `course --id` | 成功，4 个表格、55 条页面文本 |
| `bysj` | 成功，当前账号合法空结果 |
| `lookup` | 12 种语义全部成功：单位、年级、学院、专业、班级、校区、课程类别/性质/归属、教学方式、时间、节次 |
| `selected-courses --blocks/--chosen/--credits/--evaluation-status` | 4 条辅助只读路径全部成功；交互菜单可从真实板块上下文中选择 |
| `profile --section primary-major` / `secondary-major` / `unassigned-major` / `records` / `academic-years` | 成功，合法空结果 |
| `profile --section exam-levels` / `family` / `classes` / `selected-courses` | 成功，分别为 3 / 1 / 1 / 46 条 |
| `profile --section selection-status` | 成功，状态码 1 |

## PDF 外部限制

当前账号下两个 PDF 命令未能在真实接口成功生成文件：

- `schedule-pdf`：Go 与 TypeScript 均返回 `PROTOCOL_CHANGED`，服务端未返回有效 PDF。
- `academia-pdf`：Go 与 TypeScript 均返回远端错误，TypeScript 明确为 HTTP 404。

两种实现表现一致，因此这不是 Go 重写回归。PDF 请求链、同源重定向、PDF 文件头校验、原子落盘和覆盖策略已由本地集成测试覆盖；真实生成能力取决于当前账号的打印模块权限与远端服务状态。

完整接口矩阵见 [`interface-coverage.md`](interface-coverage.md)。

## 2026-12-04：Go 迁移审查与网络优化本地回归

本轮未访问真实教务系统，未复用账号或执行选课；上述 2026-11-12 的真实接口结论未重新验证。

- `make check`：通过（`go vet` + 全部 Go 测试）。
- `go test -race -shuffle=on -count=1 ./...`：通过。
- `go test ./internal/infrastructure/httpclient -race -shuffle=on -count=10`：通过。
- `npm run check`：通过，原 TypeScript 191 项测试全部通过。
- Linux amd64 构建、`--version`/`--help` 冒烟：通过。
- Windows amd64、macOS arm64 交叉编译：通过。
- `git diff --check`：通过。
- 新增 TS → Go 命令/长选项迁移契约，原版 19 个命令均保留；Go 共注册 22 个命令。
- 新增 HTTP/1.1 与 HTTP/2 的连接复用、并发上限、排队取消、总时限、退避资源释放、按副作用重试、写请求断连不重放、响应大小与截断测试。
- 本地网络基准每项 3 次，结果、前提与后续选课接入边界见 [网络准备审查](go-network-readiness.md)。
- 本轮未重新运行漏洞数据库扫描；不把历史 `govulncheck` 结论当成今日扫描结果。

## 2026-12-04：Go 主入口、选课实现与真实限制复验

以下是同日第二阶段增量，区别于上节只做本地网络优化。该验证阶段版本为 `2.0.0-dev.0`，当时尚未发布或推送；也未提交真实选课/退课。后续主线/npm 发布操作单独核对 GitHub Actions 与 npm 注册表，不改变以下真实接口验收边界。

### 实现与本地验证

- 原19个TS命令/长参数源级迁移检查保留，Go注册24个命令，新增selection/enroll；写操作不加入查询菜单。
- Go主入口和npm发布链路切换完成：薄启动器、六平台CGO=0二进制、版本/SHA256清单、精确包白名单，TypeScript只作基线，不进新发布包。
- `make check`：通过（go vet及所有Go测试）。
- `go test -race -shuffle=on -count=1 ./...`：通过。
- 应用、选课日志、HTTP网络和jwgl四包10轮race/随机顺序回归：通过。
- `npm run check`：通过（类型检查、架构/PII门禁、原TS191项测试、Go启动器测试）；新增启动器测试最终7项通过，覆盖JSON/退出码、信号、校验、无shell执行、选课参数及mock只读selection/check。
- `npm run test:install`：通过，六平台交叉编译及SHA256/精确打包清单通过；实际tarball在离线、PATH无Go、禁用安装hooks、omit devDependencies环境下安装并执行Go版本/help成功，无业务JS回退和生产依赖。其他操作系统只做交叉编译，并非实际运行验收。
- `make vuln`：通过，2026-12-04本机govulncheck报告 `No vulnerabilities found.`（工具v1.10.0；可达性扫描不等于所有供应链风险为零）。
- `git diff --check`：通过；PII门禁扩展到未忽略的待入库文件，避免只扫已跟踪文件遗漏新增夹具。

选课测试含真实HTTP适配器+应用状态机+文件日志联测：模拟服务器已提交但断开回包、服务器未确认且断开回包，重新创建同源客户端/日志后均只发生1次提交；另有真实子进程文件锁测试和Cookie注入不能继承旧选课账号身份的回归测试。未使用真实账号作为写测试夹具。

### 当前真实接口结果（只记录状态/数量）

| 2026-12-04操作 | 结果 |
|---|---|
| 选课Index | HTTP200，iskxk=0，当前不属于选课阶段，无板块tab |
| 2026/3已选列表 | 14条 |
| 已有板块Display / Choosed | HTTP200 HTML片段；关闭期字段为空，不代表开放期上下文验证通过 |
| schedule-pdf | PROTOCOL_CHANGED，未返回有效PDF，没有生成输出文件 |
| academia-pdf | REMOTE_SERVER_ERROR，HTTP404，没有生成输出文件 |

没有全量重跑2026-11-12的53条只读端点，也没有真实提交选课或退课。官方PDF失败原因可能与账号/远端模块或契约变化有关，目前证据不足以归因，也不能宣称已修复。

### 仍需用户授权的受控验收

开放期核对真实板块和分页、补脱敏夹具，并由用户明确指定合法教学班后，授权一次普通选课及已选列表确认。特殊权重/志愿、教材、组合班等未实现路径应继续转网页，不删除安全判断强行提交。详见 [Go选课说明](go-enrollment.md)。
