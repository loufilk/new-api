// Dola video models served by an upstream that takes xAI's video generation
// fields, such as the Grok group of a Sub2API gateway, which also accepts the
// OpenAI Videos paths: POST /v1/videos, GET /v1/videos/{id} and
// GET /v1/videos/{id}/content. Another New API gateway running this plugin
// serves the same paths, so the driver does not branch on ctx.upstream.
// Installed by upload; bind it as the upstream task plugin of a New API channel.
export const meta = {
  apiVersion: 1,
  key: "dola-video",
  name: "Dola Video",
  description: {
    en: "Dola video generation through an upstream that takes xAI video fields",
    zh: "通过兼容 xAI 视频参数的上游调用 Dola 视频生成",
  },
  version: "1.1.0",
  author: { name: "chuanapi" },
  models: ["dola2.0", "dola2.5"],
  fetchMode: "per_task",
  upstreams: ["vendor", "new_api"],
  protocols: ["openai_video"],
};

// The canvas offers 4 to 30 seconds; the upstream checks what each model takes.
const MAX_DURATION = 30;

// xAI reports pending, done, failed and expired; another New API gateway
// reports the OpenAI Videos states.
const STATUSES = {
  queued: "QUEUED",
  submitted: "QUEUED",
  pending: "IN_PROGRESS",
  processing: "IN_PROGRESS",
  in_progress: "IN_PROGRESS",
  running: "IN_PROGRESS",
  done: "SUCCESS",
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

// The first value that is set: an explicit xAI field wins over the canvas's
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
  if (typeof url === "string" && url.trim()) return { url: url.trim() };
  throw new Error(name + " must be a URL or {url}");
}

// Builds xAI's generation body from xAI's own fields or from what the canvas
// sends: seconds, and metadata with resolution, ratio, generate_audio and
// Ark-style content whose image roles are first_frame, last_frame and
// reference_image. Only xAI's fields are sent, so size and watermark are
// dropped. Reference videos and audio have no generation field and are refused
// before anything is charged. Running it on its own output gives the same body.
function xaiRequest(req) {
  const metadata = plainObject(req.metadata) || {};
  const prompt = trimmed(req.prompt);
  if (!prompt) throw new Error("field prompt is required");
  const body = { prompt: prompt };

  const seconds = firstSet([req.duration, req.seconds]);
  if (seconds !== undefined) {
    const duration = typeof seconds === "string" ? Number(seconds.trim()) : seconds;
    if (typeof duration !== "number" || !Number.isInteger(duration) || duration < 1 || duration > MAX_DURATION)
      throw new Error("seconds must be a whole number from 1 to " + MAX_DURATION);
    body.duration = duration;
  }

  // adaptive (Ark) and auto leave the aspect ratio to the first frame.
  const ratio = trimmed(firstSet([req.aspect_ratio, metadata.ratio])).toLowerCase();
  if (ratio && ratio !== "adaptive" && ratio !== "auto") {
    if (!/^\d+:\d+$/.test(ratio)) throw new Error("aspect ratio must look like 16:9");
    body.aspect_ratio = ratio;
  }

  const resolution = trimmed(firstSet([req.resolution, metadata.resolution])).toLowerCase();
  if (resolution) {
    if (!/^\d+p$/.test(resolution)) throw new Error("resolution must look like 720p");
    body.resolution = resolution;
  }

  const audio = firstSet([req.generate_audio, metadata.generate_audio]);
  if (audio !== undefined) {
    if (typeof audio !== "boolean") throw new Error("generate_audio must be true or false");
    body.generate_audio = audio;
  }

  let image = firstSet([req.image, req.input_reference]);
  image = image === undefined ? null : mediaURL(image, "image");
  let lastFrame = req.last_frame === undefined || req.last_frame === null ? null : mediaURL(req.last_frame, "last_frame");
  const referenceList = firstSet([req.reference_images]) || [];
  const content = firstSet([metadata.content]) || [];
  if (!Array.isArray(referenceList)) throw new Error("reference_images must be an array");
  if (!Array.isArray(content)) throw new Error("metadata.content must be an array");
  const references = referenceList.map(function (item, index) {
    return mediaURL(item, "reference_images[" + index + "]");
  });
  content.forEach(function (item, index) {
    const part = plainObject(item) || {};
    if (part.type === "text") return;
    if (part.type !== "image_url") throw new Error("reference videos and audio are not supported");
    const url = mediaURL(part.image_url, "metadata.content[" + index + "].image_url");
    if (part.role === "reference_image") references.push(url);
    else if (part.role === "last_frame" && !lastFrame) lastFrame = url;
    else if (part.role !== "last_frame" && !image) image = url;
    else throw new Error("only one first frame and one last frame are supported");
  });
  if (image) body.image = image;
  if (lastFrame) body.last_frame = lastFrame;
  if (references.length) body.reference_images = references;

  let action = "text_to_video";
  if (references.length) action = "reference_to_video";
  else if (image || lastFrame) action = "image_to_video";
  return { action: action, body: body };
}

function failureReason(body) {
  const error = body.error;
  if (plainObject(error) && trimmed(error.message)) return trimmed(error.message);
  if (typeof error === "string" && error.trim()) return error.trim();
  return trimmed(firstSet([body.message, body.fail_reason])) || "task failed";
}

export function buildSubmitRequest(ctx) {
  const request = xaiRequest(ctx.requestBody || {});
  return {
    url: ctx.baseUrl + "/v1/videos",
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json", Authorization: "Bearer " + ctx.apiKey },
    body: Object.assign(request.body, { model: ctx.upstreamModel || ctx.model }),
  };
}

// xAI answers with request_id, an OpenAI Videos upstream with id.
export function parseSubmitResponse(ctx, resp) {
  const body = plainObject(resp && resp.body) || {};
  const taskId = trimmed(firstSet([body.request_id, body.id, body.task_id]));
  if (!taskId) throw new Error("task_id is empty");
  return { taskId: taskId, taskData: body };
}

export function buildQueryRequest(ctx) {
  return {
    url: ctx.baseUrl + "/v1/videos/" + encodeURIComponent(ctx.taskId),
    method: "GET",
    headers: { Accept: "application/json", Authorization: "Bearer " + ctx.apiKey },
  };
}

export function parseTaskResult(ctx, body, response) {
  const data = plainObject(body);
  // xAI answers 202 while the video renders.
  if (!data && response && response.status === 202) return { status: "IN_PROGRESS" };
  const reported = trimmed(data && data.status);
  const status = STATUSES[reported.toLowerCase()];
  if (!status) return { status: "UNKNOWN", reason: "unrecognized status: " + reported };
  if (status === "FAILURE") return { status: status, reason: failureReason(data) };
  if (status === "SUCCESS") {
    // xAI reports a moderated video as done with respect_moderation false and
    // no URL. A Sub2API upstream charges only a done video with a URL, so the
    // task fails and the reservation is refunded.
    const video = plainObject(data.video);
    if (reported.toLowerCase() === "done" && (!video || video.respect_moderation === false || !trimmed(video.url))) {
      const moderated = Boolean(video && video.respect_moderation === false);
      return { status: "FAILURE", reason: moderated ? "The generated video was blocked by content moderation." : "The upstream finished without a video." };
    }
    return { status: status };
  }
  // The host shows 100% for finished tasks; a stale upstream value must not replace it.
  const result = { status: status };
  const progress = Number(data.progress);
  if (Number.isFinite(progress) && progress > 0 && progress < 100) result.progress = progress + "%";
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
    headers: { Authorization: "Bearer " + ctx.apiKey },
  };
}

export const protocols = {
  openai_video: {
    decodeRequest(ctx) {
      const req = ctx.body && ctx.body.kind === "json" ? plainObject(ctx.body.value) : null;
      if (!req) throw new Error("JSON object required");
      const request = xaiRequest(req);
      return { kind: "submit", model: ctx.model, action: request.action, requestBody: Object.assign(request.body, { model: ctx.model }) };
    },
    // The host fills in the id, status, progress and times. The upstream's
    // request id and video URL stay private: clients download through
    // /v1/videos/{id}/content.
    render(ctx, task) {
      if (task.status !== "FAILURE") return { object: "video" };
      return { object: "video", error: { code: "video_generation_failed", message: trimmed(task.fail_reason) || "video generation failed" } };
    },
  },
};
