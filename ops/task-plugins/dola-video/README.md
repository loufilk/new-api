# dola-video 任务插件

为 `dola2.0`、`dola2.5` 提交视频任务的上传型任务插件。上游需要接受 xAI 视频生成的请求字段，例如 Sub2API 网关里 Grok 平台的分组；Sub2API 也接受 OpenAI Videos 的路径。

- 提交：`POST /v1/videos`。请求体转换成 xAI 字段：`prompt`、`duration`（整数秒，1 到 30）、`aspect_ratio`、`resolution`、`generate_audio`、`image`、`last_frame`、`reference_images`，`model` 换成渠道映射后的上游模型名。
- 查询：`GET /v1/videos/{id}`，任务编号取 `request_id`，没有时取 `id` 或 `task_id`。
- 下载：`GET /v1/videos/{id}/content`。

## 请求转换

画布「网关视频」脚本发送 OpenAI Videos 形式的 JSON，插件按下表转换。请求里已有 xAI 字段时以它为准。

| 画布字段 | 上游字段 |
| --- | --- |
| `seconds` | `duration` |
| `metadata.ratio` | `aspect_ratio`；`adaptive`、`auto` 不发送，由首帧决定 |
| `metadata.resolution` | `resolution`，转成小写，如 `720p` |
| `metadata.generate_audio` | `generate_audio` |
| `metadata.content` 中 `role` 为 `first_frame` 的图片 | `image: {url}` |
| `metadata.content` 中 `role` 为 `last_frame` 的图片 | `last_frame: {url}` |
| `metadata.content` 中 `role` 为 `reference_image` 的图片 | `reference_images: [{url}]` |
| `input_reference` | `image: {url}` |

不发送 `size`、`metadata.watermark` 和其他字段。参考视频、参考音频没有对应的 xAI 生成字段，请求会在计费前以 400 拒绝，所以画布的视频编辑、视频续写和带视频或音频的全能参考用不了这两个模型。只接受 JSON 请求体，不接受 multipart。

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
2. 打开视频渠道（New API 类型），在「上游任务插件」中选择 `dola-video`。上游直接接受 `dola2.0` 时，不要添加模型映射。
3. 检查 `dola2.0`、`dola2.5` 的价格。任务提交不接受含 `fixed()` 的表达式价格（例如 `tier("request", fixed(1.76))`），会返回 400 `model_price_error`，请求不会发往上游。请改用按次价格，或在模型定价的「Dola Video」页签为该服务方单独设价。上传插件后，若对话框提示「还没设置价格」，说明价格还不能用于任务。
4. 用一次真实提交确认上游接受这些字段、返回的状态值和 `/content` 下载。若不同，先修改插件和 `fixture.json`，再重新上传。
