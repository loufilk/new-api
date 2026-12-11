// Dola video models served by FlowNode Studio's video API: POST /v1/videos
// with model, prompt, duration, ratio and public image URLs, then
// GET /v1/videos/{id} and GET /v1/videos/{id}/content. Another New API gateway
// running this plugin serves the same paths and accepts the same body, so the
// driver does not branch on ctx.upstream.
// Installed by upload; bind it as the upstream task plugin of a New API channel.
export const meta = {
  apiVersion: 1,
  key: "dola-video",
  name: "Dola Video",
  description: {
    en: "Dola video generation through FlowNode Studio's video API",
    zh: "通过 FlowNode Studio 视频接口调用 Dola 视频生成",
  },
  version: "1.2.0",
  author: { name: "chuanapi" },
  models: ["dola2.0", "dola2.5"],
  fetchMode: "per_task",
  upstreams: ["vendor", "new_api"],
  protocols: ["openai_video"],
};

// FlowNode Studio's limits per model; other names only get the 1 to 30 check
// and the upstream decides.
const DURATIONS = {
  "dola2.0": { min: 5, max: 15, text: "5 to 15 seconds" },
  "dola2.5": { values: [5, 10, 15], text: "5, 10 or 15 seconds" },
};
const MAX_DURATION = 30;
const MAX_IMAGES = 9;

const STATUSES = {
  queued: "QUEUED",
  submitted: "QUEUED",
  pending: "IN_PROGRESS",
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

function trimmed(value) {
  return value === undefined || value === null ? "" : String(value).trim();
}

function plainObject(value) {
  return value && typeof value === "object" && !Array.isArray(value) ? value : null;
}

// The first value that is set: a FlowNode field wins over the canvas's
// metadata.
function firstSet(values) {
  return values.find(function (value) {
    return value !== undefined && value !== null && value !== "";
  });
}

function mediaURL(value, name) {
  const object = plainObject(value);
  let url = object ? (object.url !== undefined ? object.url : object.image_url) : value;
  if (plainObject(url)) url = url.url;
  if (typeof url === "string" && url.trim()) return url.trim();
  throw new Error(name + " must be a URL or {url}");
}

function list(value, name) {
  if (value === undefined || value === null) return [];
  if (!Array.isArray(value)) throw new Error(name + " must be an array");
  return value;
}

// The channel's Base URL may be given with or without FlowNode's /v1.
function apiBase(ctx) {
  return trimmed(ctx.baseUrl).replace(/\/+$/, "").replace(/\/v1$/, "");
}

// Builds FlowNode's body from its own fields or from what the canvas sends:
// seconds, and metadata with ratio and Ark-style content whose image roles are
// first_frame, last_frame and reference_image. Images go to images in the
// order given. The resolution is fixed per model, and audio, watermark and size
// have no field, so they are dropped. Dola takes no reference videos or audio,
// which are refused before anything is charged. Running it on its own output
// gives the same body.
function studioRequest(req, model) {
  const metadata = plainObject(req.metadata) || {};
  const prompt = trimmed(req.prompt);
  if (!prompt) throw new Error("field prompt is required");
  const body = { prompt: prompt };

  const seconds = firstSet([req.duration, req.seconds]);
  if (seconds !== undefined) {
    const duration = typeof seconds === "string" ? Number(seconds.trim()) : seconds;
    if (typeof duration !== "number" || !Number.isInteger(duration) || duration < 1 || duration > MAX_DURATION)
      throw new Error("seconds must be a whole number from 1 to " + MAX_DURATION);
    const limit = DURATIONS[model];
    if (limit && (limit.values ? limit.values.indexOf(duration) < 0 : duration < limit.min || duration > limit.max))
      throw new Error(model + " takes " + limit.text);
    body.duration = duration;
  }

  // adaptive (Ark) and auto leave the ratio to the upstream.
  const ratio = trimmed(firstSet([req.ratio, req.aspect_ratio, metadata.ratio])).toLowerCase();
  if (ratio && ratio !== "adaptive" && ratio !== "auto") {
    if (!/^\d+:\d+$/.test(ratio)) throw new Error("ratio must look like 16:9");
    body.ratio = ratio;
  }

  if (list(req.videos, "videos").length || list(req.audios, "audios").length)
    throw new Error("reference videos and audio are not supported");
  const images = list(req.images, "images").map(function (item, index) {
    return mediaURL(item, "images[" + index + "]");
  });
  const single = firstSet([req.image, req.input_reference]);
  if (single !== undefined) images.push(mediaURL(single, "image"));
  if (req.last_frame !== undefined && req.last_frame !== null) images.push(mediaURL(req.last_frame, "last_frame"));
  const references = list(req.reference_images, "reference_images");
  references.forEach(function (item, index) {
    images.push(mediaURL(item, "reference_images[" + index + "]"));
  });
  let referenceMode = references.length > 0;
  list(metadata.content, "metadata.content").forEach(function (item, index) {
    const part = plainObject(item) || {};
    if (part.type === "text") return;
    if (part.type !== "image_url") throw new Error("reference videos and audio are not supported");
    images.push(mediaURL(part.image_url, "metadata.content[" + index + "].image_url"));
    if (part.role === "reference_image") referenceMode = true;
  });
  if (images.length > MAX_IMAGES) throw new Error("at most " + MAX_IMAGES + " images are supported");
  if (images.length) body.images = images;

  let action = "text_to_video";
  if (referenceMode) action = "reference_to_video";
  else if (images.length) action = "image_to_video";
  return { action: action, body: body };
}

function failureReason(body) {
  const error = body.error;
  if (plainObject(error) && trimmed(error.message)) return trimmed(error.message);
  if (typeof error === "string" && error.trim()) return error.trim();
  return trimmed(firstSet([body.message, body.fail_reason])) || "task failed";
}

export function buildSubmitRequest(ctx) {
  const model = ctx.upstreamModel || ctx.model;
  const request = studioRequest(ctx.requestBody || {}, model);
  return {
    url: apiBase(ctx) + "/v1/videos",
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json", Authorization: "Bearer " + ctx.apiKey },
    body: Object.assign(request.body, { model: model }),
  };
}

// FlowNode answers with id (vtask_...); task_id and request_id are fallbacks.
export function parseSubmitResponse(ctx, resp) {
  const body = plainObject(resp && resp.body) || {};
  const taskId = trimmed(firstSet([body.id, body.task_id, body.request_id]));
  if (!taskId) throw new Error("task_id is empty");
  return { taskId: taskId, taskData: body };
}

export function buildQueryRequest(ctx) {
  return {
    url: apiBase(ctx) + "/v1/videos/" + encodeURIComponent(ctx.taskId),
    method: "GET",
    headers: { Accept: "application/json", Authorization: "Bearer " + ctx.apiKey },
  };
}

export function parseTaskResult(ctx, body) {
  const data = plainObject(body) || {};
  const reported = trimmed(data.status);
  const status = STATUSES[reported.toLowerCase()];
  if (!status) return { status: "UNKNOWN", reason: "unrecognized status: " + reported };
  if (status === "FAILURE") return { status: status, reason: failureReason(data) };
  // The host shows 100% for finished tasks; a stale upstream value must not replace it.
  const result = { status: status };
  const progress = Number(data.progress);
  if (status !== "SUCCESS" && Number.isFinite(progress) && progress > 0 && progress < 100) result.progress = progress + "%";
  return result;
}

export function listArtifacts(task) {
  return task.status === "SUCCESS" ? [{ key: "video", type: "video" }] : [];
}

// FlowNode's video URLs are relative and need the same key, so the host
// downloads through the content path.
export function buildContentRequest(ctx) {
  if (ctx.artifactKey !== "video") throw new Error("artifact_not_found");
  return {
    url: apiBase(ctx) + "/v1/videos/" + encodeURIComponent(ctx.upstreamTaskId) + "/content",
    method: ctx.clientRequest.method,
    headers: { Authorization: "Bearer " + ctx.apiKey },
  };
}

export const protocols = {
  openai_video: {
    decodeRequest(ctx) {
      const req = ctx.body && ctx.body.kind === "json" ? plainObject(ctx.body.value) : null;
      if (!req) throw new Error("JSON object required");
      const request = studioRequest(req, ctx.model);
      return { kind: "submit", model: ctx.model, action: request.action, requestBody: Object.assign(request.body, { model: ctx.model }) };
    },
    // The host fills in the id, status, progress and times. The upstream's
    // task id, price and video URL stay private: clients download through
    // /v1/videos/{id}/content.
    render(ctx, task) {
      if (task.status !== "FAILURE") return { object: "video" };
      return { object: "video", error: { code: "video_generation_failed", message: trimmed(task.fail_reason) || "video generation failed" } };
    },
  },
};
