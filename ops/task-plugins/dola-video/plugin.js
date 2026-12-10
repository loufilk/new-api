// Dola video models served by an upstream that speaks the OpenAI Videos API
// (POST /v1/videos, GET /v1/videos/{id}, GET /v1/videos/{id}/content).
// Installed by upload; bind it as the upstream task plugin of a New API channel.
export const meta = {
  apiVersion: 1,
  key: "dola-video",
  name: "Dola Video",
  description: {
    en: "Dola video generation through an OpenAI Videos API compatible upstream",
    zh: "通过兼容 OpenAI Videos 接口的上游调用 Dola 视频生成",
  },
  version: "1.0.1",
  author: { name: "chuanapi" },
  models: ["dola2.0", "dola2.5"],
  fetchMode: "per_task",
  upstreams: ["vendor", "new_api"],
  protocols: ["openai_video"],
};

const STATUSES = {
  queued: "QUEUED",
  pending: "QUEUED",
  submitted: "QUEUED",
  processing: "IN_PROGRESS",
  in_progress: "IN_PROGRESS",
  running: "IN_PROGRESS",
  completed: "SUCCESS",
  succeeded: "SUCCESS",
  success: "SUCCESS",
  failed: "FAILURE",
  failure: "FAILURE",
  cancelled: "FAILURE",
  canceled: "FAILURE",
  expired: "FAILURE",
};

function auth(ctx) {
  return { Authorization: "Bearer " + ctx.apiKey };
}

function failureReason(body) {
  const error = body.error;
  if (error && typeof error === "object" && String(error.message || "").trim()) return String(error.message).trim();
  if (typeof error === "string" && error.trim()) return error.trim();
  if (String(body.fail_reason || "").trim()) return String(body.fail_reason).trim();
  return "task failed";
}

export function buildSubmitRequest(ctx) {
  const body = Object.assign({}, ctx.requestBody || {}, { model: ctx.upstreamModel || ctx.model });
  if (!String(body.prompt || "").trim()) throw new Error("field prompt is required");
  return {
    url: ctx.baseUrl + "/v1/videos",
    method: "POST",
    headers: Object.assign({ "Content-Type": "application/json" }, auth(ctx)),
    body: body,
  };
}

export function parseSubmitResponse(ctx, resp) {
  const body = (resp && resp.body) || {};
  const taskId = body.id || body.task_id;
  if (!taskId) throw new Error("task_id is empty");
  return { taskId: String(taskId), taskData: body };
}

export function buildQueryRequest(ctx) {
  return { url: ctx.baseUrl + "/v1/videos/" + encodeURIComponent(ctx.taskId), method: "GET", headers: auth(ctx) };
}

export function parseTaskResult(ctx, body) {
  body = body || {};
  const mapped = STATUSES[String(body.status || "").toLowerCase()];
  const result = { status: mapped || "UNKNOWN" };
  if (!mapped) result.reason = "unrecognized status: " + String(body.status || "");
  // The host shows 100% for finished tasks; a stale upstream value must not replace it.
  const progress = Number(body.progress);
  if ((mapped === "QUEUED" || mapped === "IN_PROGRESS") && Number.isFinite(progress) && progress > 0 && progress < 100)
    result.progress = progress + "%";
  if (mapped === "FAILURE") result.reason = failureReason(body);
  return result;
}

export function listArtifacts(task) {
  return task.status === "SUCCESS" ? [{ key: "video", type: "video" }] : [];
}

export function buildContentRequest(ctx) {
  if (ctx.artifactKey !== "video") throw new Error("artifact_not_found");
  return {
    url: ctx.baseUrl + "/v1/videos/" + encodeURIComponent(ctx.upstreamTaskId) + "/content",
    method: ctx.clientRequest.method,
    headers: auth(ctx),
  };
}

export const protocols = {
  openai_video: {
    decodeRequest(ctx) {
      if (!ctx.body || ctx.body.kind !== "json" || !ctx.body.value || typeof ctx.body.value !== "object" || Array.isArray(ctx.body.value))
        throw new Error("JSON object required");
      const req = ctx.body.value;
      return {
        kind: "submit",
        model: ctx.model,
        action: req.input_reference || req.image ? "image_to_video" : "text_to_video",
        requestBody: Object.assign({}, req, { model: ctx.model }),
      };
    },
    render(ctx, task) {
      if (task.data && typeof task.data === "object" && !Array.isArray(task.data)) return task.data;
      return { id: task.task_id, object: "video", status: "unknown" };
    },
  },
};
