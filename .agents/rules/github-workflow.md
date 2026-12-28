---
trigger: model_decision
description: "工作树、私密资料、后端测试、Git 与 Issue/PR 门禁"
---

# Git 与验证

## 工作树与回退

- **脏树禁令**：有未提交改动时，**严禁** `git stash`、`git checkout` 或 `git reset`。
- 先核分支、状态及工作树，保留已有改动与工作树。`~/new-api` 只读常驻 main，每任务在外部建独立 `git worktree` 和分支，编辑、装依赖、生成及测试均在其中，沿用原 PR 目标。项目独立私密文件放 `~/config/new-api/`（目录 0700、文件 0600），共享凭证留原位，凭证禁入 Git、示例和日志。
- 热修先核容器标签 (`io.chuanapi.source.base`, `org.opencontainers.image.version`)；推新远端分支先确认。
- **已推提交回退**：撤/改已推提交**必先建备份分支**，仅用 `--force-with-lease=<branch>:<expected-sha>` (禁裸 `--force`)。
- **门禁扫描**：提交前跑 `~/.agents/skills/newapi-feature-delivery/scripts/secret-scan.sh` 验 0 命中 (`SQL_DSN`/`LOG_SQL_DSN`/`REDIS_CONN_STRING`/`SESSION_SECRET`/`CRYPTO_SECRET` 禁入库)；`go test ./architecture/...` 对比当前基线 0 新违规；禁刷 `web/scripts/lint-compiler-im17.json`，仅撤销本人误改。

## Issue 与 PR

- **Issue**：先逐项过 `.agents/github/CHECKS.md` (超范围拒收、文档/代码自查、必填事实、查重)，未过即停；通过后以 `.agents/github/ISSUE.md` 作全文 (遵 `CHECKS.md` Writing，禁用网页表单)。
- **PR**：
  1. 核对 `git config user.{name,email}` 与历史核心维护者 (`git log` 高频作者)，**禁改 `git config`**；非核心账号在 PR 正文声明 AI 生成/辅助。
  2. 项目所有者 PR 中文用 `.github/PULL_REQUEST_TEMPLATE.md`，英文用 `.github/PULL_REQUEST_TEMPLATE/en.md`，除非所有者明确要求，禁填 `.agents/github/PR.md`；其他 Agent PR 必过 `.agents/github/CHECKS.md` 并以 `.agents/github/PR.md` 作全文 (0 破折号 `—`、0 AI 套话、单句 `<25` 词、附实测命令与结构/流程图)。
  3. **禁用 `gh pr edit`** (`Projects (classic)` 错)，一律用 `gh api -X PATCH repos/<owner>/<repo>/pulls/<pr> -F body=@<file>`。

## 后端测试质量

- 保护真实行为、API 契约、账务不变量、数据兼容和回归路径。禁刷覆盖、仅证明可运行、重复分支或为测试扭曲协议。能测外部行为时禁锁死私有常量、字段列表、内部实现或布局。
- 优先确定性表测，明确输入、精确预期，在夹具初始化数据库、请求上下文、分组、设置与缓存。禁用随机输入、大循环、sleep、耗时比较或只记日志充当模糊、压力、冒烟或性能测试。
- 新增或大改 Go 测试必用 `github.com/stretchr/testify/require` 做准备及致命断言，`github.com/stretchr/testify/assert` 做非致命比较。仅为可复用业务不变量写断言助手。删间接回归用例时补更小的直接测试。
- 按影响范围验 `TEST_*_DSN`（`grep -c SKIP`）、`baseline-diff.sh`、`test_dashboard_route_contract.py`。
