import { useSyncExternalStore } from "react";
import { uploadApi } from "./api/uploads";
import { createUploadQueue, type QueueSnapshot } from "./upload-queue";

/** 整个页面只有一个上传队列：曲库页卸载后上传照常进行，回到上传页时接着显示。 */
export const uploadQueue = createUploadQueue(uploadApi);

export function useUploadQueue(): QueueSnapshot {
  return useSyncExternalStore(uploadQueue.subscribe, uploadQueue.snapshot);
}
