# Go 选课实现与验收边界

日期：2026-12-04。允许边界见 [ADR-0009](adr/0009-go-primary-and-enrollment.md)。**未执行真实选课、退课或其他教务业务写入。**

## 已实现

- `selection`：当前阶段、学年学期、账号可用板块；指定板块分页查询可选课程/教学班。
- `enroll`：显式完整目标，默认只读预检；`--confirm` 最多一次写入；`--check` 只核对。
- 预检：轮次、板块权限/时间、课程归属、单教学班、余量、冲突、必要提交上下文；未知特殊流程失败关闭。
- 有界容量等待：0..30 分钟、最多600次；默认轮询间隔3秒。命令级传输还限制同进程每次请求启动至少间隔3秒，包含只读重试；跨进程提交由账号锁串行，但独立只读进程不共享节流预算。
- 持久日志：同账号+同源所有目标跨进程互斥；学期+课程+教学班共享记录，换板块不能绕过。Unix 使用 flock/O_NOFOLLOW；Windows 使用 LockFileEx。提交前0600临时文件/fsync/原子替换，Unix目录同步，Windows MoveFileEx WRITE_THROUGH。
- 会话和凭证：操作固定账号；只读恢复后账号变更立即停止；手动注入Cookie先清空旧身份/信任/凭证，资料查询失败不能继承旧账号。内存凭证绑定目标、账号和退出代数，30秒、单次消费、最多16个，不写盘不输出。
- 写入不重试：不用 withReauth，不重放body，不使用虚假的幂等键。回包丢失后只查已选列表，不重复提交。

## 真实只读验证

2026-12-04 低频使用已有账号会话：

| 操作 | 结果 | 能证明什么 |
|---|---|---|
| 选课Index | HTTP200，`iskxk=0`，“当前不属于选课阶段”，无板块tab | 关闭状态可解析；**不能证明开放时流程可用** |
| 2026/3 已选课程 | 14条 | 当前已选查询可用；不公开课程/个人明细 |
| 已有板块 Display | HTTP200，HTML片段 | 路径可访问；关闭期大量上下文为空 |
| 已有板块 Choosed | HTTP200，HTML片段 | 只读端点可访问，不把它当作写入验收 |

原始HTML只保存在私有临时目录，不进入仓库、夹具或npm包。没有在关闭阶段尝试提交、枚举写参数或探测退课。

## 协议依据

依据学校公开的 `js/comp/jwglxt/xkgl/xsxk/zzxkYzb.js`、`zzxkYzbZy.js`、`zzxkYzbChoosedZy.js`；不是第三方旧API路径猜测。所有请求限制同源，功能码 N253512。

1. Index：明确 `iskxk=1` 才开放；解析 `queryCourse(this,kklxdm,xkkz_id,njdm_id,zyh_id,xkkz_xh)` 或 first* 默认上下文。必须有有效 `xkxnm/xkxqm` 和账号板块，不能猜ID。
2. Display：POST `xkkz_id,kklxdm,xszxzt,njdm_id,zyh_id,kspage=0,jspage=0`；片段不能切换板块/类别/学期。`isinxksj=1` 且 `sfkxk=1` 才继续。
3. Catalog：`zzxkyzb_cxZzxkYzbPartDisplay.html`，返回 `tmpList`，课程行分页 `kspage=1,jspage=10`，下一页11/20；不是jqGrid。每行 `kcrow` 必须合法，重复教学班共享课程行号。JSON的hasMore保守判断，不把截断页当全量。
4. Classes：`zzxkyzbjk_cxJxbWithKchZzxkYzb.html`，注意 **jk**；`jxb_id` 用于查询核对，**do_jxb_id** 才是提交动作标识。容量/已选人数必须完整、非负，不猜余量。
5. Conflict：`zzxkyzb_cxCtKcZyZzxkYzb.html`，提交 `jxb_ids=do_jxb_id,xkxnm,xkxqm,kch_id,sfyxsksjct`；仅明确flag=1通过，不模拟用户点确认。
6. Submit：`zzxkyzbjk_xkBcZyZzxkYzb.html`，表单为
   `jxb_ids,kch_id,kcmc,rwlx,rlkz,cdrlkz,rlzlkz,sxbj,xxkbj,qz,cxbj,xkkz_id,njdm_id,zyh_id,kklxdm,xklc,xkxnm,xkxqm,jcxx_id`。
   普通选课qz=0、教材ID空；容量控制任一为1时sxbj=1。页面若提供CSRF则同源携带，不生成/猜测token。
7. flags 1/3/6 表示服务器接受，仍需已选核对；-1、0、2为已理解的明确拒绝；其他结果或解析/网络失败均按未知处理。

## 状态机与失败恢复

```text
默认预检 -> ready / full（不写远端、不写提交日志）
--check -> confirmed / not-selected / unknown（只查，不提交）
--confirm -> 加锁 -> 加载历史 -> 查询已选
  已选存在 -> confirmed（不重复写）
  历史submitting/unknown/confirmed -> unknown（不重发）
  可继续 -> 只读预检/容量等待 -> fsync submitting -> 单次发送
    明确拒绝 -> rejected（下次显式运行至少冷却30秒）
    其他结果 -> 查已选 -> confirmed / unknown
```

调用方取消后不派生脱离context的补偿网络任务；仍把本地状态留为unknown/submitting。文件系统失败退出6；选课不可用、明确拒绝、结果未知退出7。`--check` 从未提交且未选中时返回not-selected，不把纯查询污染成“待确认”。日志损坏/权限不安全/目标不匹配均阻止发送。

日志不是服务端幂等保证。清空状态目录、跨设备或外部网页同时操作仍可能绕过本地知识，不提供“删除日志强行重试”命令。`logout` 仅清理会话，不删除选课日志、不撤销选课。

## 测试与剩余验收

本地测试覆盖：开放/关闭/畸形页面、分页与越界、未知工作流、组合班/教材/冲突拒绝、缺失动作ID/容量/上下文、精确提交字段、凭证单次/过期/退出/换账号、成功/拒绝/未知结果码、901/503不重放、提交先落盘、回包丢失后已选核对、跨进程锁及取消、重启不重发、损坏/符号链接/权限日志、默认预检及check不提交。

**尚未完成**：开放期真实页面/有数据分页契约验收，以及用户明确授权的一次真实普通选课后核对。当前严格开关校验可能拒绝学校未覆盖的合法配置；应采集脱敏开放期夹具后补支持，不能通过删安全判断或乱填默认值来“做成能提交”。

不包含退课、批量/一键写入、权重/志愿/组合班/教材特殊流程、验证码绕过、定时多目标高频调度。网络基准不代表学校吞吐或选课成功率。
