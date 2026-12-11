# dola-video 任务插件

为 `dola2.0`、`dola2.5` 提交视频任务的上传型任务插件，上游是 FlowNode Studio 的视频接口（`https://canvas.flownode.eu.cc/v1`）。上游是另一个装了本插件的 New API 网关时，路径和请求体相同。

- 提交：`POST /v1/videos`，只接受 JSON。请求体为 `model`（渠道映射后的上游模型名）、`prompt`、`duration`（整数秒）、`ratio`、`images`（图片公网直链）。
- 查询：`GET /v1/videos/{id}`，任务编号取 `id`（形如 `vtask_...`），没有时取 `task_id` 或 `request_id`。
- 下载：`GET /v1/videos/{id}/content`，带同一把 Key。

渠道的 API 地址填 `https://canvas.flownode.eu.cc`。插件也接受以 `/v1` 结尾的地址。API 密钥要用在 FlowNode Studio 控制台（`/console/keys`）创建的 Key，`flownode.eu.cc` 的 Key 会返回 401 `API Key 无效`。

## 请求转换

画布「网关视频」脚本发送 OpenAI Videos 形式的 JSON，插件按下表转换。请求里已有 FlowNode 字段时以它为准。

| 画布字段 | 上游字段 |
| --- | --- |
| `seconds` | `duration` |
| `metadata.ratio` | `ratio`；`adaptive`、`auto` 不发送，由上游决定（默认 `16:9`） |
| `metadata.content` 中的图片（首帧、尾帧、参考图） | `images`，按原顺序 |
| `input_reference`、`image`、`last_frame`、`reference_images` | `images`，按此顺序 |

时长限制：`dola2.0` 为 5 到 15 秒，`dola2.5` 只有 5、10、15 秒，其他模型名只检查 1 到 30 秒。图片最多 9 张。超出时在计费前以 400 拒绝。

分辨率由 FlowNode 按模型固定（Dola 为 720p），所以不发送 `metadata.resolution`；`generate_audio`、`watermark`、`size` 没有对应字段，也不发送。Dola 不接受参考视频和参考音频，请求会在计费前以 400 拒绝，所以画布的视频编辑、视频续写和带视频或音频的全能参考用不了这两个模型。只接受 JSON 请求体，不接受 multipart。

## 任务状态

| 上游状态 | 任务状态 |
| --- | --- |
| `queued`、`submitted` | 排队 |
| `pending`、`processing`、`in_progress`、`running` | 生成中 |
| `completed`、`succeeded`、`success` | 成功 |
| `failed`、`failure`、`cancelled`、`canceled`、`expired` | 失败，原因取 `error.message` |

FlowNode 失败不扣费；本站失败时退回预扣额度。FlowNode 返回的视频地址是相对路径，需要带 Key 访问，所以插件经 `/content` 下载。查询接口返回给客户端的视频对象不含上游的任务编号、价格和视频地址，客户端经 `/v1/videos/{id}/content` 下载。

## 本地校验

```bash
go test ./plugins/ -run TestUploadedTaskPluginsCompileAndPassFixtures
```

这个测试在 CI 中对 `ops/task-plugins/*` 执行编译和 `fixture.json` 回放。构建过前端（有 `web/dist`）时，也可以用 `go run . plugin lint` 和 `go run . plugin test --fixture` 单独检查。

## 安装

1. 在后台「任务插件」页（`/task-plugins`）上传 `plugin.js` 并启用。改版后先提高 `meta.version`，再上传。
2. 打开视频渠道（New API 类型），API 地址填 `https://canvas.flownode.eu.cc`，API 密钥填 FlowNode Studio 的 Key，在「上游任务插件」中选择 `dola-video`。上游直接接受 `dola2.0` 时，不要添加模型映射。
3. 检查 `dola2.0`、`dola2.5` 的价格。任务提交不接受含 `fixed()` 的表达式价格（例如 `tier("request", fixed(1.76))`），会返回 400 `model_price_error`，请求不会发往上游。请改用按次价格，或在模型定价的「Dola Video」页签为该服务方单独设价。上传插件后，若对话框提示「还没设置价格」，说明价格还不能用于任务。
4. 用一次真实提交确认上游接受这些字段、返回的状态值和 `/content` 下载。若不同，先修改插件和 `fixture.json`，再重新上传。
