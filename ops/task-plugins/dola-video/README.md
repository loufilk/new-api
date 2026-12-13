# dola-video 任务插件（FlowNode Video）

为 FlowNode 视频集群（Sub2API 网关里 Grok 平台的分组）提交视频任务的上传型任务插件。插件声明该分组的 32 个模型：`dola2.0`、`dola2.5`、`seedance-*`、`seedance2.0-*`、`seedance2.5-*`、`h3-*` 和 `minimax-h3-768p`，完整列表见 `plugin.js` 的 `meta.models`。插件键保持 `dola-video`，已按 `dola-video::<模型>` 设置的服务方价格继续生效。

- 提交：`POST /v1/videos`，请求体见下文「请求转换」，`model` 换成渠道映射后的上游模型名。
- 查询：`GET /v1/videos/{id}`，任务编号取 `request_id`，没有时取 `id` 或 `task_id`。
- 下载：`GET /v1/videos/{id}/content`。

## 请求转换

画布「网关视频」脚本发送 OpenAI Videos 形式的 JSON。插件按模型名选择两种请求体之一。

### 名字带分辨率的模型

名字里有 `-480`、`-720`、`-768`、`-1080`、`-2k` 或 `-4k` 一段的模型（如 `seedance2.0-720-js`、`h3-2k-sec`），分辨率由模型名决定。插件只发送 FlowNode 文档给出的字段：`model`、`prompt`、`duration`、`ratio`（来自 `metadata.ratio`），以及下表的图片字段。插件不发送 `resolution`、`aspect_ratio` 和 `generate_audio`，所以画布关闭声音也会得到带声音的视频。画布按名字锁定这类模型的清晰度（canvas-studio H80）。

2026-12-11 在生产 #216 上的结果：

- `seedance2.0-720-js` 接受这种请求体，生成了 1280x720、5 秒、带音轨的视频。
- `seedance2.0-720-fast` 拒绝了试过的四种请求体（xAI 字段带或不带 `resolution`、加 `size` 和 `ratio`、以及上面这种），上游返回 400「该模型不支持所选分辨率」。这是上游对该模型的限制，插件无法绕开。
- `seedance2.5-720-wen-sec` 同样对上面这种请求体回 400「该模型不支持所选分辨率」，而 `seedance2.5-480-wen-sec` 接受同样的请求体。在上面这种请求体里加上 `"resolution": "720p"`（试用版本 1.4.4，已回滚）后，`720-wen-sec` 和 `720-fast` 仍回同样的 400，不扣费。两个模型已从渠道 #216 移除。
- `minimax-h3-768p` 只支持图生视频：`images` 为空时上游返回 400「该模型只支持图生视频，请在 images 里至少提供 1 张参考图」，不扣费。

### 其他模型

`dola2.0`、`dola2.5`、`seedance-933`、`seedance2.0-933-C`、`seedance2.5-V` 等名字不带分辨率的模型按下表转换（名字带分辨率的模型也用下表的图片字段），请求里已有 `duration`、`aspect_ratio`、`resolution` 等字段时以它为准。2026-12-11 `dola2.0`、`dola2.5` 收到 `generate_audio` 时回 400「该模型不支持参数：generate_audio」，所以所有模型都不发送 `generate_audio`，比例一律用 FlowNode 的 `ratio`。

| 画布字段 | 上游字段 |
| --- | --- |
| `seconds` | `duration` |
| `metadata.ratio` | `ratio`；`adaptive`、`auto` 不发送，由首帧决定 |
| `metadata.resolution` | `resolution`，转成小写，如 `720p` |
| `metadata.generate_audio` | 不发送 |
| `metadata.content` 中的首帧、尾帧、参考图，以及 `image`、`input_reference`、`last_frame`、`reference_images`、`images` | `images`：图片直链列表，依次为首帧、尾帧、参考图 |

`seedance2.0-933-C`、`dola2.5`、`seedance2.0-720-js` 只接受 5、10、15 秒。插件把时长换成最近的一档，距离相同时取较长的一档，FlowNode 自己的画布也是这样做的。2026-12-12，`seedance2.0-933-C` 收到 6 秒请求时回「视频时长仅支持 5、10、15 秒」。这三个模型按次计费，换档不改变扣费。

不发送 `size`、`metadata.watermark` 和其他字段。参考视频、参考音频在 FlowNode 上没有对应字段，请求会在计费前以 400 拒绝，所以画布的视频编辑、视频续写和带视频或音频的全能参考用不了这些模型。只接受 JSON 请求体，不接受 multipart。

## 计费

- 名字以 `-sec` 结尾的 15 个模型按秒计费。用量 `seconds` 是插件发给上游的 `duration`，整数 1 到 30；请求没给时长时插件发 5 秒，并按 5 秒计费。FlowNode 也按请求的 `duration` 计费。价格写成 `tier("base", u("seconds") * 每秒单价)`。
- 其他模型按次计费，插件不上报用量。价格写成 `tier("request", 单价)`。
- 价格写在模型级（「默认价格」页签）即可，「FlowNode Video」页签会沿用模型级表达式。只有模型级表达式用了 `fixed()` 时，才需要在「FlowNode Video」页签单独设价。
- 按秒模型的模型级价格别留成 `u("seconds") * 0`。只在「FlowNode Video」页签设价、保存时，控制台会把模型级存成这个 0 价表达式，模型列表也会显示 0/秒。
- 任务完成时插件不改写用量，按提交时的用量结算。

## 任务状态

| 上游状态 | 任务状态 |
| --- | --- |
| `queued`、`submitted` | 排队 |
| `pending`、`processing`、`in_progress`、`running`，以及没有响应体的 202 | 生成中 |
| `done`，且 `video.url` 不为空 | 成功 |
| `completed`、`succeeded`、`success` | 成功 |
| `done`，但没有视频或 `video.respect_moderation` 为 `false` | 失败，退回预扣额度 |
| `failed`、`failure`、`cancelled`、`canceled`、`expired` | 失败 |

Sub2API 只对带视频地址的 `done` 扣费，所以没有视频的 `done` 按失败处理。查询接口返回给客户端的视频对象不含上游的任务编号和视频地址，客户端经 `/v1/videos/{id}/content` 下载。

## 本地校验

```bash
go test ./plugins/ -run TestUploadedTaskPluginsCompileAndPassFixtures
```

这个测试在 CI 中对 `ops/task-plugins/*` 执行编译和 `fixture.json` 回放。构建过前端（有 `web/dist`）时，也可以用 `go run . plugin lint` 和 `go run . plugin test --fixture` 单独检查。

## 安装

1. 在后台「任务插件」页（`/task-plugins`）上传 `plugin.js` 并启用。改版后先提高 `meta.version`，再上传。
2. 打开视频渠道（New API 类型，Base URL 为 Sub2API 网关地址，如 `https://flownode.eu.cc`），在「上游任务插件」中选择 FlowNode Video（`dola-video`），并在「插件扩展」里选中要提供的模型。没有插件声明的模型会以 400 `invalid_api_platform` 失败。上游直接接受模型名时，不要添加模型映射。
3. 检查每个要提供的模型的价格。任务提交不接受含 `fixed()` 的表达式价格（例如 `tier("request", fixed(2.64))`），会返回 400 `model_price_error`，请求不会发往上游。请改用不含 `fixed()` 的表达式：按次模型如 `tier("request", 2.64)`，按秒模型如 `tier("base", u("seconds") * 0.22)`。上传插件后，若对话框提示「还没设置价格」，说明这些模型的价格还不能用于任务。
4. 用一次真实提交确认上游接受这些字段、返回的状态值和 `/content` 下载。若不同，先修改插件和 `fixture.json`，再重新上传。
