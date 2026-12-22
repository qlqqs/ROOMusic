import { apiRequest, apiUpload, decode as d, errorBodyOf, isApiError, type ApiResponse } from "../../../shared/api";
import type { BatchStatus, ChunkResult, CreatedBatch, UploadApi, UploadFileState, UploadManifest } from "../upload-queue";
import { scanStatuses } from "./decoders";

// 管理员网页上传（.trellis/spec/backend/library-upload-contracts.md）。

const base = "/api/v1/library/uploads";

export const uploadBatchStatuses = ["uploading", "finished", "cancelled", "interrupted"] as const;
export const uploadFileStates = ["pending", "staged", "same", "skipped", "published", "failed", "cancelled"] as const;
export const uploadFolderStatuses = ["pending", "uploading", "done", "cancelled", "failed"] as const;
type ServerFileState = (typeof uploadFileStates)[number];

/** GET /targets：启用中的音乐目录，能否写入与剩余空间（读不到时为 0）。 */
const targetsDecoder = d.object({
  items: d.array(
    d.object({
      root_id: d.uuid(),
      name: d.string({ min: 1 }),
      path: d.string({ min: 1 }),
      writable: d.boolean(),
      available_bytes: d.integer({ min: 0 }),
    }),
    { max: d.unbounded },
  ),
});
export const decodeUploadTargets = d.defineDecoder(targetsDecoder);
export type UploadTargetDTO = d.Infer<typeof targetsDecoder>["items"][number];

const batchInfoShape = {
  id: d.uuid(),
  status: d.oneOf(uploadBatchStatuses),
  /** 目录被移除后为 null。 */
  root_id: d.nullable(d.uuid()),
  root_name: d.nullable(d.string({ min: 1 })),
  created_at: d.timestamp(),
  updated_at: d.timestamp(),
  finished_at: d.nullable(d.timestamp()),
  scan_id: d.nullable(d.uuid()),
  scan_status: d.nullable(d.oneOf(scanStatuses)),
  /** 用访问令牌上传时是当时的令牌名称；网页上传为 null。 */
  token_name: d.nullable(d.string({ min: 1 })),
};

const fileDecoder = d.object({
  id: d.uuid(),
  relative_path: d.string({ min: 1 }),
  size: d.integer({ min: 0 }),
  received: d.integer({ min: 0 }),
  state: d.oneOf(uploadFileStates),
  error: d.nullable(d.string()),
});

const batchDecoder = d.object({
  ...batchInfoShape,
  folders: d.array(
    d.object({
      id: d.uuid(),
      /** 零散文件组为 null。 */
      name: d.nullable(d.string({ min: 1 })),
      status: d.oneOf(uploadFolderStatuses),
      track_count: d.integer({ min: 0 }),
      total_bytes: d.integer({ min: 0 }),
      files: d.array(fileDecoder, { max: d.unbounded }),
    }),
    { max: d.unbounded },
  ),
});
export const decodeUploadBatch = d.defineDecoder(batchDecoder);
export type UploadBatchDTO = d.Infer<typeof batchDecoder>;

const recentDecoder = d.object({
  items: d.array(
    d.object({
      ...batchInfoShape,
      folder_names: d.array(d.string({ min: 1 }), { max: d.unbounded }),
      loose_count: d.integer({ min: 0 }),
      track_count: d.integer({ min: 0 }),
      failed_count: d.integer({ min: 0 }),
      skipped_count: d.integer({ min: 0 }),
    }),
    { max: 100 },
  ),
  pagination: d.object({ page: d.integer({ min: 1 }), page_size: d.integer({ min: 1 }), total: d.integer({ min: 0 }) }),
});
export const decodeRecentUploads = d.defineDecoder(recentDecoder);
export type RecentUploadsDTO = d.Infer<typeof recentDecoder>;
export type RecentUploadDTO = RecentUploadsDTO["items"][number];

/** 分块 PUT 只返回这一个文件。 */
export const decodeUploadFile = d.defineDecoder(fileDecoder);
/** 偏移不一致（409 offset_conflict）的错误详情带服务端已收到的字节数，是十进制字符串。 */
const offsetBodyDecoder = d.object({ error: d.object({ details: d.object({ offset: d.string({ pattern: /^\d+$/ }) }) }) });

export function fetchUploadTargets(signal?: AbortSignal): Promise<ApiResponse<d.Infer<typeof targetsDecoder>>> {
  return apiRequest({ method: "GET", path: `${base}/targets`, signal }, decodeUploadTargets);
}

export function fetchRecentUploads(page: number, signal?: AbortSignal): Promise<ApiResponse<RecentUploadsDTO>> {
  return apiRequest({ method: "GET", path: `${base}?page=${page}`, signal }, decodeRecentUploads);
}

/** 浏览器端的文件状态：服务端还没收全的 pending 在这边是“发送中”。 */
const clientState = (state: ServerFileState): UploadFileState => (state === "pending" ? "sending" : state);

/** 上传队列用到的接口实现。 */
export const uploadApi: UploadApi = {
  async createBatch(manifest: UploadManifest): Promise<CreatedBatch> {
    const body = { root_id: manifest.rootId, folders: manifest.folders.map((folder) => ({ name: folder.name, files: folder.files.map((file) => ({ relative_path: file.path, size: file.size })) })) };
    const { data } = await apiRequest({ method: "POST", path: base, body }, decodeUploadBatch);
    return {
      batchId: data.id,
      folders: data.folders.map((folder) => ({ folderId: folder.id, name: folder.name, files: folder.files.map((file) => ({ fileId: file.id, path: file.relative_path })) })),
    };
  },
  async putChunk(batchId, fileId, offset, chunk, signal, onProgress): Promise<ChunkResult> {
    const { data } = await apiUpload(
      {
        method: "PUT",
        path: `${base}/${encodeURIComponent(batchId)}/files/${encodeURIComponent(fileId)}?offset=${offset}`,
        form: chunk,
        signal,
        onProgress: (fraction) => onProgress(Math.round(fraction * chunk.size)),
      },
      decodeUploadFile,
    );
    return { received: data.received, state: clientState(data.state) };
  },
  currentOffset(error) {
    if (!isApiError(error) || error.failure.kind !== "http" || error.failure.code !== "offset_conflict") return null;
    return Number(offsetBodyDecoder(errorBodyOf(error), "$").error.details.offset);
  },
  async cancelFolder(batchId, folderId) {
    await apiRequest({ method: "DELETE", path: `${base}/${encodeURIComponent(batchId)}/folders/${encodeURIComponent(folderId)}` }, () => null);
  },
  async cancelBatch(batchId) {
    await apiRequest({ method: "DELETE", path: `${base}/${encodeURIComponent(batchId)}` }, () => null);
  },
  async batchStatus(batchId): Promise<BatchStatus> {
    const { data } = await apiRequest({ method: "GET", path: `${base}/${encodeURIComponent(batchId)}` }, decodeUploadBatch);
    return {
      status: data.status,
      scanId: data.scan_id,
      files: data.folders.flatMap((folder) => folder.files.map((file) => ({ fileId: file.id, state: clientState(file.state), received: file.received }))),
    };
  },
};
