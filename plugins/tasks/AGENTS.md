# plugins/tasks/AGENTS.md — JavaScript 任务插件 (Task Plugin API v1) 规范

> **范围**：实现、修改或审查 `plugins/tasks/`, `ops/task-plugins/`, `pkg/jsplugin/` (`moejs` 运行时) 及插件宿主接口前，必遵本文件、根 `AGENTS.md` 与 `relay/AGENTS.md`。

## 一、契约同步与必读文档

- 动手前**必完整读取** `docs/plugin-api/v1.md` (含元数据撰写与多语种翻译规范)。
- 修改插件契约或元数据结构时，**必同步更新** `docs/plugin-api/v1.md`、`docs/plugin-api/v1.schema.json` 与 `docs/plugin-api/v1.d.ts`。

## 二、计费字段 `description` 与 `unit` 铁律

- **数值计费字段 `description` 必写「计费对象 + 单价」**：`usageSchema` 与 `usageProfiles[].schema` 数值计费字段的 `description` 直接作管理后台**单价输入框标签**，**必须写「计费对象 + 单价」** (如 `image_count` 写 `Image generation unit price`/`图片生成单价`，**禁**写 `Generated image count`/`生成图片张数`；`seconds` 写 `Video generation unit price`/`视频生成单价`)，运行时仍返用量数量。
- **单位与文案卫生**：单位放 `unit`；协议上限、用量来源、默认值、预估与结算放代码注释。文案简短、多语种等价、**无价格数字、无句末标点**；动作、布尔与枚举条件遵 `docs/plugin-api/v1.md` 命名规则。完工前**必人工复核文案** (编译/Schema/单测无法检出错误的 `description` 语义)。
- **计费与渠道门禁**：改数值型 `usageSchema`/`usageProfiles[].schema` 或推导 `image_count`/`seconds`/任务 `metadata` 乘数时**必读 `.agents/rules/billing.md`**；`PUT /api/channel/` 改 type 60/61 渠道仅传最小字段并回读插件绑定 (防 `invalid api platform: 60`)。

## 三、严禁新建文档

- **严禁**在 `plugins/` 及其子目录 (含 `plugins/tasks/<plugin>/`) 下新建 README/CHANGELOG/指南等任何文档 (本 `plugins/tasks/AGENTS.md` 为唯一例外)；未获用户明确要求**严禁**在 `docs/` 下新增文件。
