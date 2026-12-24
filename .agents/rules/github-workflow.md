---
trigger: model_decision
description: "Mandatory Git dirty-tree worktree isolation, backup-branch force-with-lease safety, GitHub Issue/PR template selection (.agents/github/CHECKS.md vs human templates), git config verification, and gh api PR update rules."
---

# Git 工作树隔离与 GitHub Issue / PR 协作规范

## 一、脏树保护、`git worktree` 与安全回退

- **脏树禁令**：有未提交改动时，**严禁** `git stash`、`git checkout` 或 `git reset`。
- **并行与热修**：并行开发或热修用独立 `git worktree` (`../newapi-<topic>`)；热修先核容器标签 (`io.chuanapi.source.base`, `org.opencontainers.image.version`)；推新远端分支先确认。
- **已推提交回退**：撤/改已推提交**必先建备份分支**，仅用 `--force-with-lease=<branch>:<expected-sha>` (禁裸 `--force`)。
- **门禁扫描**：提交前跑 `~/.agents/skills/newapi-feature-delivery/scripts/secret-scan.sh` 验 0 命中 (`SQL_DSN`/`LOG_SQL_DSN`/`REDIS_CONN_STRING`/`SESSION_SECRET`/`CRYPTO_SECRET` 禁入库)；`go test ./architecture/...` 对比 `dee45b2d7` 0 新违规；禁刷 `web/scripts/lint-compiler-im17.json`，误全量格式化用 `git checkout --` 还原。

## 二、GitHub Issue 与 PR 模板门禁

- **Issue**：先逐项过 `.agents/github/CHECKS.md` (超范围拒收、文档/代码自查、必填事实、查重)，未过即停；通过后以 `.agents/github/ISSUE.md` 作全文 (遵 `CHECKS.md` Writing，禁用网页表单)。
- **PR**：
  1. 核对 `git config user.{name,email}` 与历史核心维护者 (`git log` 高频作者)，**禁改 `git config`**；非核心账号在 PR 正文声明 AI 生成/辅助。
  2. 项目所有者 PR 用 `.github/PULL_REQUEST_TEMPLATE.md` (`en.md`)，禁填 `.agents/github/PR.md`；其他 Agent PR 必过 `.agents/github/CHECKS.md` 并以 `.agents/github/PR.md` 作全文 (0 破折号 `—`、0 AI 套话、单句 `<25` 词、附实测命令与结构/流程图)。
  3. **禁用 `gh pr edit`** (`Projects (classic)` 错)，一律用 `gh api -X PATCH repos/<owner>/<repo>/pulls/<pr> -F body=@<file>`。
