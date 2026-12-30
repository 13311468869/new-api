// SDJ 2.5 bills the actual output video length by resolution tier. A request
// carrying a reference video uses the "with reference video" tier; the
// reference video's own length is never added to the bill. The upstream also
// pre-deducts and settles itself, while the gateway mirrors the same rule so
// the customer balance is held and refunded correctly.
const VIDEO_MODEL = "sdj-2.5";
const RESOLUTIONS = ["480p", "720p", "1080p", "4k"];
const RATIOS = ["16:9", "9:16", "4:3", "3:4", "1:1", "21:9", "adaptive", "auto"];
const DEFAULT_RESOLUTION = "720p";
const DEFAULT_DURATION = 5;
const MIN_DURATION = 4;
const MAX_DURATION = 30;
const MAX_REFERENCE_IMAGES = 30;
const MAX_REFERENCE_VIDEOS = 10;
const MAX_REFERENCE_AUDIOS = 10;

const RESOLUTION_LABELS = {
  "480p": { en: "480p", zh: "480p" },
  "720p": { en: "720p", zh: "720p" },
  "1080p": { en: "1080p", zh: "1080p" },
  "4k": { en: "4K", zh: "4K" },
};
const VIDEO_INPUT_LABELS = {
  none: { en: "No reference video", zh: "无参考视频" },
  video: { en: "With reference video", zh: "含参考视频" },
};

const USAGE_SCHEMA = {
  // Actual output video length reported by the upstream after completion.
  billing_seconds: {
    type: "number",
    unit: "second",
    description: { en: "Billed output video seconds", zh: "计费成片秒数" },
  },
  resolution: {
    enum: RESOLUTIONS,
    enumLabels: RESOLUTION_LABELS,
    description: { en: "Output video resolution", zh: "输出视频分辨率" },
  },
  video_input: {
    enum: ["none", "video"],
    enumLabels: VIDEO_INPUT_LABELS,
    description: { en: "Whether the request carries a reference video", zh: "是否携带参考视频" },
  },
};

export const meta = {
  apiVersion: 1,
  key: "sdj",
  name: "SDJ",
  icon: "SDJ",
  description: {
    en: "SDJ 2.5 high-speed video generation (text, first/last frame, multimodal reference, edit, and extend)",
    zh: "SDJ 2.5 高速视频生成（文生视频、首尾帧、多模态参考、视频编辑与延长）",
  },
  version: "1.0.0",
  author: { name: "QuantumNous" },
  baseUrl: "https://api.mai-token.com",
  models: [VIDEO_MODEL],
  fetchMode: "per_task",
  upstreams: ["vendor", "new_api"],
  usageSchema: USAGE_SCHEMA,
  usageExamples: [
    { label: "480p · 5s · 无参考", facts: { billing_seconds: 5, resolution: "480p", video_input: "none" } },
    { label: "480p · 10s · 含参考", facts: { billing_seconds: 10, resolution: "480p", video_input: "video" } },
    { label: "720p · 5s · 无参考", facts: { billing_seconds: 5, resolution: "720p", video_input: "none" } },
    { label: "720p · 10s · 含参考", facts: { billing_seconds: 10, resolution: "720p", video_input: "video" } },
    { label: "1080p · 5s · 无参考", facts: { billing_seconds: 5, resolution: "1080p", video_input: "none" } },
    { label: "1080p · 10s · 含参考", facts: { billing_seconds: 10, resolution: "1080p", video_input: "video" } },
    { label: "4k · 5s · 无参考", facts: { billing_seconds: 5, resolution: "4k", video_input: "none" } },
    { label: "4k · 10s · 含参考", facts: { billing_seconds: 10, resolution: "4k", video_input: "video" } },
  ],
  protocols: [{ name: "openai_responses", supports: ["stream", "sync", "background"] }, "openai_video"],
};

function trimmed(value) {
  return String(value === undefined || value === null ? "" : value).trim();
}

function plainObject(value) {
  return value && typeof value === "object" && !Array.isArray(value) ? value : null;
}

function apiRoot(ctx) {
  const base = trimmed(ctx && ctx.baseUrl) || "https://api.mai-token.com";
  return base.replace(/\/+$/, "");
}

function validMediaURL(value, field) {
  let url = value;
  if (plainObject(value)) {
    url = value.url !== undefined ? value.url : value.image_url !== undefined ? value.image_url : value.video_url !== undefined ? value.video_url : value.audio_url;
  }
  url = trimmed(url);
  if (!/^http:\/\/[^\s]+$/i.test(url) && !/^https:\/\/[^\s]+$/i.test(url)) {
    throw new Error(field + " must be a public HTTP/HTTPS URL");
  }
  return url;
}

function mediaList(value, field) {
  if (value === undefined || value === null || value === "") return [];
  const list = Array.isArray(value) ? value : [value];
  const result = [];
  for (const item of list) {
    const url = validMediaURL(item, field);
    if (result.indexOf(url) < 0) result.push(url);
  }
  return result;
}

function aliasValue(source, names) {
  for (const name of names) {
    if (source[name] !== undefined && source[name] !== null && source[name] !== "") return source[name];
  }
  return undefined;
}

function hasMediaAlias(source) {
  return Boolean(
    aliasValue(source, ["first_frame", "first_image", "first_frame_url", "start_frame", "image"]) !== undefined ||
      aliasValue(source, ["last_frame", "last_image", "last_frame_url", "end_frame"]) !== undefined ||
      aliasValue(source, ["reference_images", "referenceImages", "image_urls", "imageUrls", "images", "image_url"]) !== undefined ||
      aliasValue(source, ["reference_videos", "referenceVideos", "video_urls", "videoUrls", "videos", "video_url"]) !== undefined ||
      aliasValue(source, ["reference_audios", "referenceAudios", "audio_urls", "audioUrls", "audios", "audio_url"]) !== undefined
  );
}

function contentItem(item, counts) {
  const object = plainObject(item);
  if (!object) throw new Error("content items must be objects");
  const type = trimmed(object.type).toLowerCase();
  if (type === "text") {
    const text = trimmed(object.text);
    if (!text) throw new Error("content text must not be empty");
    return { type: "text", text: text };
  }
  if (type === "draft_task") throw new Error("draft_task is not supported in this release");
  const role = trimmed(object.role).toLowerCase();
  if (type === "image_url") {
    if (role !== "first_frame" && role !== "last_frame" && role !== "reference_image")
      throw new Error("image_url role must be first_frame, last_frame, or reference_image");
    const url = validMediaURL(object.image_url !== undefined ? object.image_url : object.url, "content image_url");
    if (role === "first_frame") {
      counts.firstFrame += 1;
      if (counts.firstFrame > 1) throw new Error("first_frame may only be provided once");
    } else if (role === "last_frame") {
      counts.lastFrame += 1;
      if (counts.lastFrame > 1) throw new Error("last_frame may only be provided once");
    } else {
      counts.images += 1;
      if (counts.images > MAX_REFERENCE_IMAGES) throw new Error("reference images exceed " + MAX_REFERENCE_IMAGES);
    }
    return { type: "image_url", role: role, image_url: { url: url } };
  }
  if (type === "video_url") {
    if (role && role !== "reference_video") throw new Error("video_url role must be reference_video");
    const url = validMediaURL(object.video_url !== undefined ? object.video_url : object.url, "content video_url");
    counts.videos += 1;
    if (counts.videos > MAX_REFERENCE_VIDEOS) throw new Error("reference videos exceed " + MAX_REFERENCE_VIDEOS);
    return { type: "video_url", role: "reference_video", video_url: { url: url } };
  }
  if (type === "audio_url") {
    if (role && role !== "reference_audio") throw new Error("audio_url role must be reference_audio");
    const url = validMediaURL(object.audio_url !== undefined ? object.audio_url : object.url, "content audio_url");
    counts.audios += 1;
    if (counts.audios > MAX_REFERENCE_AUDIOS) throw new Error("reference audios exceed " + MAX_REFERENCE_AUDIOS);
    return { type: "audio_url", role: "reference_audio", audio_url: { url: url } };
  }
  throw new Error("unsupported content type: " + String(object.type || ""));
}

function addAliases(source, content, counts) {
  const first = aliasValue(source, ["first_frame", "first_image", "first_frame_url", "start_frame", "image"]);
  if (first !== undefined) {
    counts.firstFrame += 1;
    if (counts.firstFrame > 1) throw new Error("first_frame may only be provided once");
    content.push({ type: "image_url", role: "first_frame", image_url: { url: validMediaURL(first, "first_frame") } });
  }
  const last = aliasValue(source, ["last_frame", "last_image", "last_frame_url", "end_frame"]);
  if (last !== undefined) {
    counts.lastFrame += 1;
    if (counts.lastFrame > 1) throw new Error("last_frame may only be provided once");
    content.push({ type: "image_url", role: "last_frame", image_url: { url: validMediaURL(last, "last_frame") } });
  }
  for (const url of mediaList(aliasValue(source, ["reference_images", "referenceImages", "image_urls", "imageUrls", "images", "image_url"]), "reference_images")) {
    counts.images += 1;
    if (counts.images > MAX_REFERENCE_IMAGES) throw new Error("reference images exceed " + MAX_REFERENCE_IMAGES);
    content.push({ type: "image_url", role: "reference_image", image_url: { url: url } });
  }
  for (const url of mediaList(aliasValue(source, ["reference_videos", "referenceVideos", "video_urls", "videoUrls", "videos", "video_url"]), "reference_videos")) {
    counts.videos += 1;
    if (counts.videos > MAX_REFERENCE_VIDEOS) throw new Error("reference videos exceed " + MAX_REFERENCE_VIDEOS);
    content.push({ type: "video_url", role: "reference_video", video_url: { url: url } });
  }
  for (const url of mediaList(aliasValue(source, ["reference_audios", "referenceAudios", "audio_urls", "audioUrls", "audios", "audio_url"]), "reference_audios")) {
    counts.audios += 1;
    if (counts.audios > MAX_REFERENCE_AUDIOS) throw new Error("reference audios exceed " + MAX_REFERENCE_AUDIOS);
    content.push({ type: "audio_url", role: "reference_audio", audio_url: { url: url } });
  }
}

function normalizeContent(source) {
  const counts = { firstFrame: 0, lastFrame: 0, images: 0, videos: 0, audios: 0 };
  const content = [];
  if (source.content !== undefined) {
    if (!Array.isArray(source.content)) throw new Error("content must be an array");
    if (hasMediaAlias(source)) throw new Error("do not mix content with top-level first_frame, last_frame, or reference aliases");
    for (const item of source.content) content.push(contentItem(item, counts));
  } else {
    addAliases(source, content, counts);
  }

  const prompt = trimmed(source.prompt);
  let hasText = false;
  for (const item of content) {
    if (item.type === "text") {
      hasText = true;
      break;
    }
  }
  if (!hasText && prompt) content.unshift({ type: "text", text: prompt });
  if (!content.length) throw new Error("prompt or content is required");
  if (counts.lastFrame && !counts.firstFrame) throw new Error("last_frame requires first_frame");
  if ((counts.firstFrame || counts.lastFrame) && counts.images) throw new Error("do not mix first/last frame with reference_image");
  return {
    content: content,
    counts: counts,
    hasText: hasText || Boolean(prompt),
  };
}

function normalizeResolution(source) {
  let raw = source.resolution;
  if (raw === undefined || raw === null || raw === "") raw = source.size;
  raw = trimmed(raw).toLowerCase();
  if (!raw) return DEFAULT_RESOLUTION;
  if (RESOLUTIONS.indexOf(raw) >= 0) return raw;
  if (raw === "4K".toLowerCase()) return "4k";
  const parts = raw.replace("*", "x").split("x");
  if (parts.length === 2) {
    const width = Number(parts[0]);
    const height = Number(parts[1]);
    if (Number.isFinite(width) && Number.isFinite(height) && width > 0 && height > 0) {
      const shorter = Math.min(width, height);
      if (shorter >= 2160) return "4k";
      if (shorter >= 1080) return "1080p";
      if (shorter >= 720) return "720p";
      return "480p";
    }
  }
  throw new Error("resolution must be one of " + RESOLUTIONS.join(", "));
}

function normalizeDuration(source, hasVideo) {
  let raw = source.duration;
  if (raw === undefined || raw === null || raw === "") raw = source.seconds;
  if (raw === undefined || raw === null || raw === "") return DEFAULT_DURATION;
  const value = typeof raw === "string" && raw.trim() !== "" ? Number(raw) : raw;
  if (typeof value !== "number" || !Number.isInteger(value)) throw new Error("duration must be an integer");
  if (value === -1) {
    if (!hasVideo) throw new Error("duration -1 requires a reference video");
    return -1;
  }
  if (value < MIN_DURATION || value > MAX_DURATION)
    throw new Error("duration must be between " + MIN_DURATION + " and " + MAX_DURATION + " seconds");
  return value;
}

function normalizeRatio(source) {
  const raw = aliasValue(source, ["ratio", "aspect_ratio"]);
  if (raw === undefined || raw === null || raw === "") return "";
  const value = trimmed(raw).toLowerCase();
  const normalized = value === "adaptive" || value === "auto" ? value : value;
  if (RATIOS.indexOf(normalized) < 0) throw new Error("ratio must be one of " + RATIOS.join(", "));
  return normalized;
}

function normalizeAudio(source) {
  let value = source.generate_audio;
  if (value === undefined || value === null) value = source.generateAudio;
  if (value === undefined || value === null) value = source.audio;
  if (value === undefined || value === null || value === "") return null;
  if (typeof value !== "boolean") throw new Error("generate_audio must be a boolean");
  return value;
}

function normalizeTaskType(source, hasVideo) {
  let raw = trimmed(source.omni_reference_task_type || source.omniReferenceTaskType).toLowerCase();
  if (!raw) raw = "auto";
  if (raw === "reference") raw = "auto";
  if (raw !== "auto" && raw !== "edit" && raw !== "extend")
    throw new Error("omni_reference_task_type must be auto, edit, or extend");
  if ((raw === "edit" || raw === "extend") && !hasVideo)
    throw new Error("omni_reference_task_type " + raw + " requires a reference video");
  return raw;
}

function validateUnsupported(source) {
  if (source.draft === true) throw new Error("draft mode is not supported in this release");
  if (source.draft_task_id !== undefined && source.draft_task_id !== null && trimmed(source.draft_task_id) !== "")
    throw new Error("draft_task_id is not supported in this release");
  if (source.callback_url !== undefined && source.callback_url !== null && trimmed(source.callback_url) !== "")
    throw new Error("callback_url is not supported; poll the task instead");
}

function normalizeRequest(source) {
  source = source || {};
  validateUnsupported(source);
  const media = normalizeContent(source);
  const hasVideo = media.counts.videos > 0;
  const taskType = normalizeTaskType(source, hasVideo);
  const duration = normalizeDuration(source, hasVideo);
  const resolution = normalizeResolution(source);
  const ratio = normalizeRatio(source);
  const audio = normalizeAudio(source);
  const body = {
    content: media.content,
    resolution: resolution,
    duration: duration,
  };
  if (ratio) body.ratio = ratio;
  if (audio !== null) body.generate_audio = audio;
  if (taskType === "edit" || taskType === "extend") body.omni_reference_task_type = taskType;

  let action = "text_to_video";
  if (taskType === "edit") action = "video_edit";
  else if (taskType === "extend") action = "video_extension";
  else if (hasVideo) action = "reference_to_video";
  else if (media.counts.firstFrame || media.counts.lastFrame) action = "image_to_video";

  return {
    body: body,
    action: action,
    facts: {
      billing_seconds: duration === -1 ? MAX_DURATION : duration,
      resolution: resolution,
      video_input: hasVideo ? "video" : "none",
    },
  };
}

function requestModel(ctx, source) {
  return trimmed((ctx && ctx.upstreamModel) || (source && source.model) || (ctx && ctx.model));
}

function usageFacts(value) {
  return normalizeRequest(value).facts;
}

export function buildSubmitRequest(ctx) {
  const normalized = normalizeRequest(ctx.requestBody || {});
  const headers = {
    Authorization: "Bearer " + ctx.apiKey,
    "Content-Type": "application/json",
    Accept: "application/json",
  };
  const idempotencyKey = trimmed(ctx.publicTaskId);
  if (idempotencyKey) headers["Idempotency-Key"] = idempotencyKey;
  return {
    url: apiRoot(ctx) + "/v1/videos",
    method: "POST",
    headers: headers,
    body: Object.assign({ model: requestModel(ctx, ctx.requestBody || {}) }, normalized.body),
    action: normalized.action,
  };
}

export function parseSubmitResponse(ctx, resp) {
  const body = plainObject(resp && resp.body) || {};
  const taskId = trimmed(body.id || body.task_id);
  if (!taskId) throw new Error("task_id is empty");
  const normalized = normalizeRequest(ctx.requestBody || {});
  return {
    taskId: taskId,
    taskData: body,
    state: {
      resolution: normalized.facts.resolution,
      video_input: normalized.facts.video_input,
      requested_seconds: normalized.facts.billing_seconds,
    },
  };
}

export function extractUsage(ctx) {
  return usageFacts(ctx.requestBody || {});
}

export function buildQueryRequest(ctx) {
  const taskId = trimmed(ctx.taskId);
  if (!taskId) throw new Error("task_id is empty");
  return {
    url: apiRoot(ctx) + "/v1/videos/" + encodeURIComponent(taskId),
    method: "GET",
    headers: { Accept: "application/json", Authorization: "Bearer " + ctx.apiKey },
  };
}

export function parseTaskResult(ctx, body) {
  const data = plainObject(body) || {};
  const status = trimmed(data.status).toLowerCase();
  const statuses = {
    queued: "QUEUED",
    pending: "QUEUED",
    in_progress: "IN_PROGRESS",
    processing: "IN_PROGRESS",
    completed: "SUCCESS",
    succeeded: "SUCCESS",
    failed: "FAILURE",
    cancelled: "FAILURE",
  };
  const mapped = statuses[status];
  const result = { status: mapped || "UNKNOWN" };
  const progress = Number(data.progress);
  if (Number.isFinite(progress) && progress > 0 && progress < 100) result.progress = progress + "%";
  if (result.status === "FAILURE") {
    result.reason = plainObject(data.error) && trimmed(data.error.message) ? trimmed(data.error.message) : "task failed";
  }
  if (!mapped) result.reason = "unrecognized status: " + String(data.status || "");
  if (result.status === "SUCCESS") {
    const url = trimmed(data.video_url || (plainObject(data.result) && data.result.video_url));
    if (url) result.url = url;
  }
  return result;
}

export function extractUsageOnComplete(task, result, body) {
  const data = plainObject(body);
  if (!data || trimmed(data.status).toLowerCase() !== "completed") return {};
  const state = plainObject(result && result.plugin_state) || plainObject(task && task.state) || {};
  const usage = plainObject(data.usage) || {};
  let seconds = Number(usage.billing_seconds);
  if (!Number.isFinite(seconds) || seconds <= 0) seconds = Number(usage.seconds);
  if (!Number.isFinite(seconds) || seconds <= 0) seconds = Number(usage.output_video_duration);
  if (!Number.isFinite(seconds) || seconds <= 0) seconds = Number(data.seconds);
  if (!Number.isFinite(seconds) || seconds <= 0) seconds = Number(state.requested_seconds);
  if (!Number.isFinite(seconds) || seconds <= 0) seconds = DEFAULT_DURATION;
  const resolution = RESOLUTIONS.indexOf(trimmed(state.resolution).toLowerCase()) >= 0
    ? trimmed(state.resolution).toLowerCase()
    : RESOLUTIONS.indexOf(trimmed(data.resolution).toLowerCase()) >= 0
    ? trimmed(data.resolution).toLowerCase()
    : DEFAULT_RESOLUTION;
  return {
    billing_seconds: Math.min(seconds, MAX_DURATION),
    resolution: resolution,
    video_input: state.video_input === "video" ? "video" : "none",
  };
}

export function listArtifacts(task) {
  return task && task.status === "SUCCESS" ? [{ key: "video", type: "video", mimeType: "video/mp4" }] : [];
}

export function buildContentRequest(ctx) {
  if (ctx.artifactKey !== "video") throw new Error("artifact_not_found");
  const taskId = trimmed(ctx.upstreamTaskId) || trimmed(ctx.taskId);
  if (!taskId) throw new Error("task_id is empty");
  return {
    url: apiRoot(ctx) + "/v1/videos/" + encodeURIComponent(taskId) + "/content",
    method: ctx.clientRequest.method,
    headers: { Authorization: "Bearer " + ctx.apiKey },
  };
}

function responsesInput(req) {
  const texts = [];
  const images = [];
  const input = req.input;
  if (typeof input === "string") texts.push(input);
  else if (Array.isArray(input)) {
    for (const item of input) {
      if (typeof item === "string") {
        texts.push(item);
        continue;
      }
      if (!item || typeof item !== "object" || Array.isArray(item)) continue;
      const content = item.content === undefined ? [item] : Array.isArray(item.content) ? item.content : [item.content];
      for (const part of content) {
        if (typeof part === "string") {
          texts.push(part);
          continue;
        }
        if (!part || typeof part !== "object" || Array.isArray(part)) continue;
        if ((part.type === "input_text" || part.type === "text") && typeof part.text === "string") texts.push(part.text);
        if (part.type === "input_image" || part.type === "image_url") {
          let image = part.image_url;
          if (image && typeof image === "object") image = image.url;
          if (trimmed(image)) images.push(trimmed(image));
        }
      }
    }
  }
  return { prompt: texts.filter(function (text) { return trimmed(text); }).join("\n"), images: images };
}

function responsesVideoText(ctx) {
  const artifact = ctx && ctx.artifacts && ctx.artifacts.video;
  const url = trimmed(artifact && artifact.url);
  if (!url) throw new Error("video artifact is unavailable");
  const escaped = url.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  return '<video controls src="' + escaped + '"></video>';
}

export const protocols = {};

protocols.openai_responses = {
  decodeRequest: function (ctx) {
    if (!ctx.body || ctx.body.kind !== "json") throw new Error("JSON body required");
    const req = ctx.body.value;
    if (!req || typeof req !== "object" || Array.isArray(req)) throw new Error("request body must be an object");
    const model = trimmed(req.model) || trimmed(ctx.model);
    if (!model) throw new Error("model is required");
    if (req.input !== undefined && typeof req.input !== "string" && !Array.isArray(req.input)) throw new Error("input must be a string or array");
    if (req.images !== undefined && !Array.isArray(req.images)) throw new Error("images must be an array");
    const input = responsesInput(req);
    const prompt = input.prompt || trimmed(req.prompt);
    const images = [];
    for (const image of [req.image, req.input_reference].concat(req.images || [], input.images)) {
      if (trimmed(image) && images.indexOf(trimmed(image)) < 0) images.push(trimmed(image));
    }
    if (!prompt && !images.length) throw new Error("input is required");
    if (images.length > 1) throw new Error("Responses input supports at most one image");
    const requestBody = { model: model };
    if (prompt) requestBody.prompt = prompt;
    if (images.length) requestBody.first_frame = images[0];
    if (Object.prototype.hasOwnProperty.call(req, "seconds")) requestBody.duration = req.seconds;
    else if (Object.prototype.hasOwnProperty.call(req, "duration")) requestBody.duration = req.duration;
    if (Object.prototype.hasOwnProperty.call(req, "size")) requestBody.size = req.size;
    if (Object.prototype.hasOwnProperty.call(req, "resolution")) requestBody.resolution = req.resolution;
    if (Object.prototype.hasOwnProperty.call(req, "ratio")) requestBody.ratio = req.ratio;
    if (Object.prototype.hasOwnProperty.call(req, "generate_audio")) requestBody.generate_audio = req.generate_audio;
    else if (Object.prototype.hasOwnProperty.call(req, "generateAudio")) requestBody.generateAudio = req.generateAudio;
    return { kind: "submit", model: model, action: images.length ? "image_to_video" : "text_to_video", requestBody: requestBody };
  },
  renderEvents: function (ctx, task, previousState) {
    const status = String(task.status || "UNKNOWN").toUpperCase();
    const value = Number(String(task.progress || "").replace("%", ""));
    const progress = Number.isFinite(value) && value >= 0 && value <= 100 ? value : null;
    const state = { status: status, progress: progress };
    if (status === "SUCCESS") {
      const text = responsesVideoText(ctx);
      const events = previousState && previousState.status === status ? [] : [{ type: "output", data: text }];
      return { events: events, state: state, done: true };
    }
    if (status === "FAILURE")
      return { events: [{ type: "error", code: "task_failed", message: task.fail_reason || "task failed" }], state: state, done: true };
    if (previousState && previousState.status === status && previousState.progress === progress) return { events: [], state: state, done: false };
    const event = { type: "progress", message: status.toLowerCase() };
    if (progress !== null) event.progress = progress;
    return { events: [event], state: state, done: false };
  },
  renderFinal: function (ctx, _task) {
    return {
      output: [
        {
          type: "message",
          status: "completed",
          role: "assistant",
          content: [{ type: "output_text", text: responsesVideoText(ctx), annotations: [], logprobs: [] }],
        },
      ],
      metadata: { vendor: "sdj" },
    };
  },
};

const legacyRenderers = {
  openai_video: function (task) {
    const statuses = { NOT_START: "queued", SUBMITTED: "queued", QUEUED: "queued", IN_PROGRESS: "in_progress", SUCCESS: "completed", FAILURE: "failed" };
    const output = {
      id: task.task_id,
      object: "video",
      model: (task.properties || {}).origin_model_name || "",
      status: statuses[task.status] || "unknown",
      progress: Number(String(task.progress || "0").replace("%", "")),
      created_at: Number(task.created_at || 0),
    };
    const completedAt = Number(task.finished_at || task.updated_at || 0);
    if (completedAt > 0) output.completed_at = completedAt;
    if (task.status === "FAILURE") output.error = { code: "video_generation_failed", message: "The video generation task failed." };
    return output;
  },
};

protocols.openai_video = {
  decodeRequest: function (ctx) {
    if (!ctx.body || ctx.body.kind !== "json") throw new Error("JSON body required; local files and multipart uploads are not supported");
    const req = ctx.body.value;
    if (!req || typeof req !== "object" || Array.isArray(req)) throw new Error("request body must be an object");
    const model = trimmed(req.model) || trimmed(ctx.model);
    if (!model) throw new Error("model is required");
    const normalized = normalizeRequest(req);
    return { kind: "submit", model: model, action: normalized.action, requestBody: Object.assign({ model: model }, normalized.body) };
  },
  render: function (ctx, task) {
    if (task.data && typeof task.data === "object" && !Array.isArray(task.data)) return task.data;
    return legacyRenderers.openai_video(task);
  },
};
