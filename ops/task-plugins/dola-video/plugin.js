// FlowNode's video models (Dola, Seedance, MiniMax H3) through the Grok group
// of FlowNode's Sub2API gateway on the OpenAI Videos paths: POST /v1/videos,
// GET /v1/videos/{id} and GET /v1/videos/{id}/content. The body uses FlowNode's
// field names (see upstreamBody). Another New API gateway
// running this plugin serves the same paths, so the driver does not branch on
// ctx.upstream. The key stays dola-video so the provider prices set for it
// keep applying.
// FlowNode's 视频集群 group (Grok platform), as its catalog lists it.
const MODELS = [
  "dola2.0",
  "dola2.5",
  "h3-2k-sec",
  "h3-768-sec",
  "minimax-h3-768p",
  "seedance-933",
  "seedance2.0-720-903",
  "seedance2.0-720-933",
  "seedance2.0-720-fast",
  "seedance2.0-720-js",
  "seedance2.0-720-tt-sec",
  "seedance2.0-933-C",
  "seedance2.5-1080-bb-sec",
  "seedance2.5-1080-pv-sec",
  "seedance2.5-1080-tt-sec",
  "seedance2.5-480-bb-sec",
  "seedance2.5-480-pv-sec",
  "seedance2.5-480-tt-sec",
  "seedance2.5-480-wen-sec",
  "seedance2.5-4k-pv-sec",
  "seedance2.5-720-allday",
  "seedance2.5-720-bb-sec",
  "seedance2.5-720-kk",
  "seedance2.5-720-official",
  "seedance2.5-720-promo",
  "seedance2.5-720-promo2",
  "seedance2.5-720-pv-sec",
  "seedance2.5-720-stable",
  "seedance2.5-720-std",
  "seedance2.5-720-tt-sec",
  "seedance2.5-720-wen-sec",
  "seedance2.5-V",
];

// FlowNode bills the -sec models per second of the requested duration
// ("计费秒数取请求的 duration"), the others per request.
const PER_SECOND_MODELS = MODELS.filter(function (name) {
  return name.endsWith("-sec");
});
const PER_SECOND_USAGE_SCHEMA = {
  // The duration sent upstream, in seconds.
  seconds: {
    type: "number",
    unit: "second",
    description: { en: "Video generation unit price", zh: "视频生成单价" },
  },
};
// Sent when a per-second request names no duration, so the billed seconds and
// FlowNode's own default cannot differ.
const DEFAULT_SECONDS = 5;

// The host bills with the per-second schema when the upstream model or the
// client's model names a per-second model, ignoring ASCII case. The plugin
// decides the same way, so it reports seconds exactly when the price asks.
function billedPerSecond(ctx) {
  return [ctx.upstreamModel, ctx.model].some(function (name) {
    return typeof name === "string" && PER_SECOND_MODELS.includes(name.toLowerCase());
  });
}

// Installed by upload; bind it as the upstream task plugin of a New API channel.
export const meta = {
  apiVersion: 1,
  key: "dola-video",
  name: "FlowNode Video",
  description: {
    en: "FlowNode video generation with Dola, Seedance and MiniMax H3 models",
    zh: "FlowNode 视频生成（Dola、Seedance、MiniMax H3）",
  },
  version: "1.4.5",
  author: { name: "chuanapi" },
  models: MODELS,
  usageProfiles: [{ models: PER_SECOND_MODELS, schema: PER_SECOND_USAGE_SCHEMA }],
  fetchMode: "per_task",
  upstreams: ["vendor", "new_api"],
  protocols: ["openai_video"],
};

// The canvas offers 4 to 30 seconds; the upstream checks what each model takes.
const MAX_DURATION = 30;

// Models that take only some durations, keyed in lower case. seedance2.0-933-C
// answered a 6-second request with "视频时长仅支持 5、10、15 秒" (2026-12-12);
// FlowNode's docs give dola2.5 and seedance2.0-720-js the same three steps. All
// three are billed per request, so the step sent changes no charge. FlowNode's
// own canvas moves a duration to the nearest step, the longer one on a tie.
const DURATION_STEPS = {
  "dola2.5": [5, 10, 15],
  "seedance2.0-720-js": [5, 10, 15],
  "seedance2.0-933-c": [5, 10, 15],
};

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

// Normalizes xAI's fields, FlowNode's ratio and images, or what the canvas
// sends: seconds, and metadata with resolution, ratio, generate_audio and
// Ark-style content whose image roles are first_frame, last_frame and
// reference_image. upstreamBody turns the result into FlowNode's body; size
// and watermark are dropped. Reference videos and audio have no generation field and are refused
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
  const ratio = trimmed(firstSet([req.aspect_ratio, req.ratio, metadata.ratio])).toLowerCase();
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
  // FlowNode's own field: images in the order given.
  const imageList = firstSet([req.images]) || [];
  if (!Array.isArray(imageList)) throw new Error("images must be an array");
  const images = imageList.map(function (item, index) {
    return mediaURL(item, "images[" + index + "]");
  });
  if (image) body.image = image;
  if (lastFrame) body.last_frame = lastFrame;
  if (references.length) body.reference_images = references;
  if (images.length) body.images = images;

  let action = "text_to_video";
  if (references.length) action = "reference_to_video";
  else if (image || lastFrame || images.length) action = "image_to_video";
  return { action: action, body: body };
}

function failureReason(body) {
  const error = body.error;
  if (plainObject(error) && trimmed(error.message)) return trimmed(error.message);
  if (typeof error === "string" && error.trim()) return error.trim();
  return trimmed(firstSet([body.message, body.fail_reason])) || "task failed";
}

// A name such as seedance2.0-720-js or h3-2k-sec already fixes the resolution.
// Such models get the body FlowNode's docs show: model, prompt, duration and
// ratio. seedance2.0-720-js took it and returned a 1280x720 video; the xAI
// body was not tried on it. seedance2.0-720-fast refused every body tried,
// this one included, with "该模型不支持所选分辨率".
const NAMED_RESOLUTION = /-(?:480|720|768|1080|2k|4k)(?:p)?(?:-|$)/i;

// The body sent to FlowNode for this request. Billing reads its duration, so
// the seconds charged are the seconds FlowNode is asked for.
function upstreamBody(ctx) {
  const body = xaiRequest(ctx.requestBody || {}).body;
  const model = ctx.upstreamModel || ctx.model;
  // FlowNode answers 400 "该模型不支持参数：generate_audio" (dola2.0, dola2.5,
  // 2026-12-11) and names the aspect ratio "ratio", so every model gets
  // FlowNode's fields. Only models whose name leaves the resolution open get it.
  delete body.generate_audio;
  if (body.aspect_ratio) body.ratio = body.aspect_ratio;
  delete body.aspect_ratio;
  if (NAMED_RESOLUTION.test(model)) delete body.resolution;
  // FlowNode takes every picture as a URL in images, first frame first:
  // minimax-h3-768p answers 400 "请在 images 里至少提供 1 张参考图" without it.
  const images = [body.image, body.last_frame].concat(body.reference_images || [], body.images || [])
    .filter(Boolean)
    .map(function (item) { return item.url; });
  delete body.image;
  delete body.last_frame;
  delete body.reference_images;
  delete body.images;
  if (images.length) body.images = images;
  if (billedPerSecond(ctx) && body.duration === undefined) body.duration = DEFAULT_SECONDS;
  const steps = DURATION_STEPS[String(model).toLowerCase()];
  if (steps && body.duration !== undefined) {
    const wanted = body.duration;
    body.duration = steps.reduce(function (best, step) {
      const gap = Math.abs(step - wanted) - Math.abs(best - wanted);
      return gap < 0 || (gap === 0 && step > best) ? step : best;
    });
  }
  body.model = model;
  return body;
}

export function buildSubmitRequest(ctx) {
  return {
    url: ctx.baseUrl + "/v1/videos",
    method: "POST",
    headers: { "Content-Type": "application/json", Accept: "application/json", Authorization: "Bearer " + ctx.apiKey },
    body: upstreamBody(ctx),
  };
}

// Per-second models reserve and settle on the duration sent, which xaiRequest
// bounds to 1..MAX_DURATION. Per-request models report nothing.
export function extractUsage(ctx) {
  if (!billedPerSecond(ctx)) return {};
  return { seconds: upstreamBody(ctx).duration };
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
