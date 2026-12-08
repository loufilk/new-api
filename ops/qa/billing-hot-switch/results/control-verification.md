# 计费模式控制与后台界面验证记录

## 已实现

- 复用现有 SpeedBillingPanel，提供 strict / speed_first 目标选择、确认和状态刷新。
- 专用 GET /api/billing/speed/mode 与 PUT /api/billing/speed/mode；写入携带 expected_revision。RootAuth、PAT 精确 billing:read/billing:write、现有限流与审计继续生效。
- 模式目标与节点同步通知在同一 PostgreSQL 事务中提交。普通 option 写入不能绕过控制接口。
- 节点显式上报 capability、runtime_ready、实际 gateway / worker 能力和 control revision。每个仍登记的节点都必须在线且确认当前版本；缺 topic、旧 capability 或离线登记都阻止新目标。集群同时需要 gateway 和 settlement worker。
- 模式保存只确认目标已请求。完成状态同时检查节点 ACK 与逐账户进度；单个阻塞账户保留原模式，其他账户可继续，管理员仍能取消或改目标。
- 展示有效账户模式、等待与阻塞计数、原因分组及最多 20 条账户样本。GET 的目标、节点和账户汇总使用同一捕获版本；尚未扫描的账户显示最新目标与等待更新原因。
- 在运行请求的 billing mode 由请求准入快照固定；本控制实现不修改启动 Enabled 标记。

## 验证结果

| 检查 | 结果 | 证据 |
| --- | --- | --- |
| PostgreSQL 控制 CAS、通知事务回滚、重载、旧节点与角色能力 | 通过 | control-1model.log |
| 节点显式 ACK 与 task completion | 通过 | control-2sync.log |
| Root 与 PAT 路由权限合同 | 通过 | control-4routes.log |
| 已登记 stale 节点仍阻止控制更新 | 通过 | control-5model-stale.log |
| stale 节点不自动完成同步，显式退休后可完成 | 通过 | control-6sync-stale.log |
| 实际 handler 文件的非法请求与逐账户 blocker 合同 | 通过 | control-8handler-files.log |
| 新界面与原面板行为测试 | 17 / 17 通过 | control-frontend-tests-final.log |
| 最后文案微调后 TS/TSX lint | 通过 | control-frontend-status-polish-lint.log |
| 最后文案微调后 15 个 TS/TSX/locale 文件格式 | 通过 | control-frontend-status-polish-format.log |

handler 定向通过命令如下；使用原生产文件和原测试文件：

```sh
GOMAXPROCS=2 GOGC=50 go test -p 1 -tags api_only -count=1 \
  -run '^TestBillingMode(UpdateRejectsInvalidRequestsBeforeMutation|AdmissionAllowsTargetCancellationWithBlockedAccounts)$' \
  -timeout=180s controller/speed_billing.go controller/speed_billing_test.go
```

两次 controller 整包尝试均在无关 OpenAI SDK v3 编译阶段收到 signal: killed，保留在 control-3controller.log 和 control-7controller.log。因此本记录只确认上述实际 handler 文件合同通过。最后 GET 同版本汇总的一行微调交由主流程最终编译验证。

两次完整 TypeScript 检查进程均被资源限制终止，未产生 TS 诊断。主流程负责最终独占 TypeScript 检查、build 和浏览器验证；本记录不替代该结果。

详细命令、退出码和源文件 SHA256 见 control-go-verification.json、control-frontend-final.json、control-frontend-status-polish.json。部署、请求准入、账户切换及完整端到端验证由对应主流程记录汇总。
