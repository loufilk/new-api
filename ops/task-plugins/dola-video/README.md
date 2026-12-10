# dola-video 任务插件

为 `dola2.0`、`dola2.5` 提交视频任务的上传型任务插件。上游需要兼容 OpenAI Videos 接口：

- 提交：`POST /v1/videos`，JSON 请求体原样转发，`model` 换成渠道映射后的上游模型名。
- 查询：`GET /v1/videos/{id}`，按 `status` 映射任务状态。`queued`、`pending`、`submitted` 表示排队，`processing`、`in_progress`、`running` 表示生成中，`completed`、`succeeded`、`success` 表示成功，`failed`、`failure`、`cancelled`、`canceled`、`expired` 表示失败。
- 下载：`GET /v1/videos/{id}/content`。

只接受 JSON 请求体，不接受 multipart。画布的「网关视频」脚本发送的就是 JSON。

## 本地校验

```bash
go run . plugin lint ops/task-plugins/dola-video/plugin.js
go run . plugin test ops/task-plugins/dola-video/plugin.js --fixture ops/task-plugins/dola-video/fixture.json
```

`plugins/uploaded_task_plugins_test.go` 在 CI 中对 `ops/task-plugins/*` 执行同样的检查。

## 安装

1. 在后台「任务插件」页（`/task-plugins`）上传 `plugin.js` 并启用。改版后先提高 `meta.version`，再上传。
2. 打开视频渠道（New API 类型），在「上游任务插件」中选择 `dola-video`。上游直接接受 `dola2.0` 时，不要添加模型映射。
3. 检查 `dola2.0`、`dola2.5` 的价格。任务提交不接受含 `fixed()` 的表达式价格（例如 `tier("request", fixed(1.76))`），会返回 400 `model_price_error`，请求不会发往上游。请改用按次价格，或在模型定价的「Dola Video」页签为该服务方单独设价。上传插件后，若对话框提示「还没设置价格」，说明价格还不能用于任务。
4. 用一次真实提交确认上游的状态值和 `/content` 下载。若上游的状态值或下载方式不同，先修改插件和 `fixture.json`，再重新上传。
