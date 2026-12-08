# im.23 选择性上游修复定向验收

执行时间：2026-12-08 10:56:32–10:56:41（Asia/Shanghai）。源码提交为 `578657d1a72e73dba4ec7c04f5d3cb4c4cfd63e0`，tree 为 `a20a0fb7ef9a25d95d2696c74b4a4db8d23f83c0`。读取本仓库 `AGENTS.md` 与 `.agents/rules/billing.md` 后执行；本轮未修改产品源码。

## 结果

| 验收范围 | 顶层测试 | 叶子测试 | 含父项及子项通过标记 | 结果 |
| --- | ---: | ---: | ---: | --- |
| Claude schema 与 toolconv | 7 | 15 | 18 | 通过 |
| Chat / Responses 转 Claude 的受影响入口 | 6 | 26 | 32 | 通过 |
| Gemini inline 用量、缺失用量、终态与失败流 | 21 | 70 | 78 | 通过 |
| 合计 | **34** | **111** | **128** | **0 失败、0 跳过** |

另在 `relaykit/` 内执行 **`GOWORK=off go build -p 1 ./...`**，exit 0，确认模块独立构建。所有执行均为 Go 1.27.4、`GOMAXPROCS=2`、`GOGC=30`、`GOMEMLIMIT=768MiB`、`go -p 1`。测试使用 `-count=1`，每组 timeout 为 120 秒；Gemini 根模块测试使用 `-tags api_only`。

`source.json` 保存提交、tree、局部源码 SHA256 与执行开始时的工作区状态；`summary.json` 保存每条完整命令、执行时间、退出码和真实测试数。执行前后 relaykit、Gemini 源码及相关 Go 依赖文件的 SHA256 完全一致。其他代理同时处理 Canvas 和 UI，其修改没有进入此定向验收范围。

## 与官方修复的源码核对

### Claude 顶层组合 schema

核对来源：[官方 5ff8157d](https://github.com/QuantumNous/new-api/commit/5ff8157dd22cf37764cb963bd455bbf6687d3ec3)。本分支保留官方的转换合同：顶层 `oneOf` / `anyOf` / `allOf` 合成对象，同名且不同定义的属性移入属性级 `anyOf`，必填项分别取交集或并集，保留原顶层必填项和其他关键词，并返回 `claude_top_level_schema_union_flattened` 诊断。

相对官方版本，本分支有三处减少重复工作：

1. 初次 JSON 解码同时识别三个组合关键词；普通 schema 不再进入额外扫描，原始字节与属性顺序保留。
2. 同名属性的语义去重保存首次解码结果，比较时不再反复解码已有变体。
3. 组合属性用已验证的原始 JSON 拼接，省去额外 map 编码。

定向用例覆盖普通 schema 字节不变、组合分支合并、同名不同 schema、语义相同变体去重、必填项交并集、空属性分支、Responses 工具转换诊断，以及 Chat / Responses 转 Claude 的工具历史入口。Chat 工具参数解码失败仍保留我方不打印原始参数的日志处理。

### Gemini inline 媒体用量

核对来源：[官方 3333fc67](https://github.com/QuantumNous/new-api/commit/3333fc67661f35eed392e3e8cb2bc9fe7277c638)。本分支按官方修复区分 image 与 PCM audio：非空图像保留既有估值；有效 16 位 PCM 从采样率、声道与有效 base64 字节数计算时长；不可测音频、损坏数据和空载荷不会冒充图像。上游已提供 completion 用量时保留上游值。

本分支还保留现有业务合同并减少流式开销：

- 失败、取消或缺终态的流只保留 provider 已报告用量，成功路径才应用本地估算。
- 先合并累计 provider 用量；已有 completion 用量后停止额外媒体扫描与文本留存。
- base64 校验只返回有效字节数，不分配完整解码后的媒体副本。
- 继续用原模型身份 `OriginModelName` 做本地文本估算。
- 音频估值写入 completion audio 明细；在需要兜底时替换旧 AUDIO 明细，图像兜底则清除旧 AUDIO 明细，保持结算分类与数量一致。
- token 转换沿用 `common.QuotaFromFloat` 饱和规则。

本轮 70 个 Gemini 叶子用例覆盖流式/非流式、音频分块累计、MIME 大小写、损坏 base64、非完整 PCM sample、图像空载荷、prompt-only metadata、provider completion 优先、旧 AUDIO 明细替换/清除、首帧用量、模型别名、独立终态帧、上游错误、提前结束和客户端交付失败。测试全部通过，未发现需要改动的协议实现。

## 复现

在同一目录布局下执行：

```bash
python ops/qa/speed-canvas-integration/results/upstream/run-focused.py
```

脚本依次执行三个定向测试组和 relaykit 独立构建，将原始 Go JSON 记录、stderr、源码身份和汇总写到当前目录。复跑前另存已有结果，以保留每次执行记录。
