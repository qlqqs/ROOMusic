import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useEffectEvent, useRef, useState } from "react";
import { type ApiFailure, describeFailure, failureOf, isOutcomeUncertain } from "../../../shared/api";
import { mediaTextLangOf } from "../../../shared/api/media-text";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { useViewerScope } from "../../auth";
import type { ArtistLinkPreviewDTO, ArtistWebSearchDTO } from "../api/decoders";
import { decideArtistCandidate, fetchArtistDescriptionModel, fetchArtistWebSearch, putArtistBio, putArtistLink, rejectArtistMedia, startArtistDescriptionModel, startArtistWebSearch, uploadArtistImage } from "../api/endpoints";
import { type DescriptionModelControls, useDescriptionModel } from "../../../shared/lib/use-description-model";
import { artistsKeys } from "../query-keys";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { artistMessages } from "../messages";

export type ArtistMediaField = "image" | "bio";

/** 标记不对之后的等待期：这段时间里可以撤回，过了才真正提交。 */
export const REJECT_UNDO_MS = 6000;

/** 上传图片的进度：本地预览在上传完成前就显示，失败时退回原来的圆章。 */
export type ArtistImageUpload = { status: "idle" } | { status: "uploading"; progress: number | null; preview: string };

export type PendingReject = { field: ArtistMediaField; since: number };

export type ArtistMediaControls = {
  upload: ArtistImageUpload;
  uploadImage: (file: File) => void;
  saveBio: (text: string) => Promise<boolean>;
  savingBio: boolean;
  reject: (field: ArtistMediaField) => void;
  undoReject: () => void;
  pendingReject: PendingReject | null;
  /** 正在等待提交或已经提交、还没刷新回来的标记：这一项先不显示。 */
  hidden: Readonly<Record<ArtistMediaField, boolean>>;
  applyLink: (preview: ArtistLinkPreviewDTO) => Promise<boolean>;
  /** 网络搜索的状态与待确认的候选；读到之前或读取失败时为 null（不显示任何网络搜索的提示）。 */
  webSearch: ArtistWebSearchDTO | null;
  /** 采纳一个候选，或不采纳（decline）它；“都不是”就是把全部候选都不采纳。正在处理的候选在 deciding 里。 */
  decideCandidates: (exceptionIds: readonly string[], decision: "accept" | "decline") => Promise<boolean>;
  deciding: boolean;
  /** 联网查找这一位（只在 webSearch.configured 且 can_start 时可用）；受理后用返回的状态更新显示。 */
  startWebSearch: () => Promise<boolean>;
  startingWebSearch: boolean;
  /** 模型补全这一位的简介：状态、排进去与进行中；写好或搁置后随刷新重读简介。 */
  descriptionModel: DescriptionModelControls;
  /** 最近一次失败的说明（就近显示在页头下方）；新的操作开始时清掉。 */
  error: string | null;
  dismissError: () => void;
};

const MAX_IMAGE_BYTES = 16 * 1024 * 1024;
const IMAGE_TYPES = ["image/jpeg", "image/png", "image/webp"];

function failureMessages(): Readonly<Record<string, string>> {
  const m = messagesFor(artistMessages);
  return {
    revision_conflict: m.revisionConflict,
    nothing_to_apply: m.nothingToApply,
    revert_conflict: m.revertConflict,
    artist_catalog_not_ready: m.catalogNotReady,
    model_not_configured: m.modelNotConfigured,
    search_unconfigured: m.searchUnconfigured,
    source_disabled: m.sourceDisabled,
  };
}

function messageOf(failure: ApiFailure | null, fallback: string): string {
  const m = messagesFor(artistMessages);
  if (failure === null) return fallback;
  if (failure.kind === "http" && failure.status === 413) return m.imageTooLarge;
  return describeFailure(failure, { context: "write", messages: failureMessages() }).message;
}

/**
 * 管理员对一位艺人的资料写入（上传图片、编辑简介、标记不对、指定对应）。悲观更新：后端确认并刷新之后才换上新资料；
 * 唯一的例外是“标记不对”——先把那一项藏起来，等 6 秒撤回期过了再提交（离开页面、再标记另一项时立即提交，页面卸载时用 keepalive）。
 * 每次写入一个幂等键；无论成败都刷新（refresh 由 app 提供：艺人与搜索的缓存）。
 */
export function useArtistMedia({ artistId, revision, refresh }: { artistId: string; revision: number; refresh: () => Promise<unknown> }): ArtistMediaControls {
  const m = useMessages(artistMessages);
  const scope = useViewerScope();
  const [upload, setUpload] = useState<ArtistImageUpload>({ status: "idle" });
  const [savingBio, setSavingBio] = useState(false);
  const [pendingReject, setPendingReject] = useState<PendingReject | null>(null);
  const [submitted, setSubmitted] = useState<Readonly<Record<ArtistMediaField, boolean>>>({ image: false, bio: false });
  const [error, setError] = useState<string | null>(null);
  const [deciding, setDeciding] = useState(false);
  const { generation } = scope;
  // 排队与处理中时每 20 秒看一次进展；其余状态不轮询（采纳、标记之后随刷新重读）。
  const webSearch = useQuery({
    queryKey: artistsKeys.webSearch(generation, artistId),
    queryFn: ({ signal }) => fetchArtistWebSearch(artistId, signal),
    select: (response) => response.data,
    refetchInterval: (query) => {
      const state = query.state.data?.data.state;
      return state === "queued" || state === "running" ? 20_000 : false;
    },
  });
  const timer = useRef<number | undefined>(undefined);
  const pending = useRef<{ artistId: string; field: ArtistMediaField; key: string } | null>(null);
  // 等待中的标记在提交时才取版本号：前一项提交并刷新后版本号已经变了。
  const latestRevision = useRef(revision);
  useEffect(() => {
    latestRevision.current = revision;
  }, [revision]);

  const settle = useCallback(async () => {
    await refresh();
    if (scope.isCurrent()) setSubmitted({ image: false, bio: false });
  }, [refresh, scope]);

  const fail = useCallback(
    (cause: unknown, fallback: string) => {
      if (!scope.isCurrent()) return;
      const failure = failureOf(cause);
      setError(isOutcomeUncertain(failure) ? m.outcomeUnknown : messageOf(failure, fallback));
    },
    [scope, m],
  );

  const commitReject = useCallback(
    (keepalive: boolean) => {
      window.clearTimeout(timer.current);
      timer.current = undefined;
      const job = pending.current;
      if (job === null) return;
      pending.current = null;
      setPendingReject(null);
      setSubmitted((current) => ({ ...current, [job.field]: true }));
      rejectArtistMedia(job.artistId, { expectedRevision: latestRevision.current, field: job.field }, job.key, keepalive)
        .catch((cause: unknown) => fail(cause, m.markFailed))
        .finally(() => void settle());
    },
    [fail, settle, m],
  );

  // 离开页面（换艺人、关标签页）时把等待中的标记提交掉，不悄悄丢弃。
  const flush = useEffectEvent(() => commitReject(true));
  useEffect(() => {
    const onHide = () => flush();
    window.addEventListener("pagehide", onHide);
    return () => {
      window.removeEventListener("pagehide", onHide);
      flush();
    };
  }, [artistId]);

  const reject = useCallback(
    (field: ArtistMediaField) => {
      if (pending.current !== null) commitReject(false);
      setError(null);
      pending.current = { artistId, field, key: newIdempotencyKey() };
      setPendingReject({ field, since: Date.now() });
      timer.current = window.setTimeout(() => commitReject(false), REJECT_UNDO_MS);
    },
    [artistId, commitReject],
  );

  const undoReject = useCallback(() => {
    window.clearTimeout(timer.current);
    timer.current = undefined;
    pending.current = null;
    setPendingReject(null);
  }, []);

  const uploadImage = useCallback(
    (file: File) => {
      setError(null);
      if (!IMAGE_TYPES.includes(file.type)) {
        setError(m.imageType);
        return;
      }
      if (file.size > MAX_IMAGE_BYTES) {
        setError(m.imageTooLarge);
        return;
      }
      const preview = URL.createObjectURL(file);
      setUpload({ status: "uploading", progress: null, preview });
      uploadArtistImage(artistId, { expectedRevision: revision, file, onProgress: (progress) => setUpload({ status: "uploading", progress, preview }) }, newIdempotencyKey())
        .catch((cause: unknown) => fail(cause, m.uploadFailed))
        .finally(() => {
          void settle().finally(() => {
            URL.revokeObjectURL(preview);
            if (scope.isCurrent()) setUpload({ status: "idle" });
          });
        });
    },
    [artistId, revision, fail, settle, scope, m],
  );

  const saveBio = useCallback(
    async (text: string) => {
      setError(null);
      setSavingBio(true);
      try {
        await putArtistBio(artistId, { expectedRevision: revision, text, lang: mediaTextLangOf(text) }, newIdempotencyKey());
        await settle();
        return true;
      } catch (cause) {
        fail(cause, m.saveBioFailed);
        void settle();
        return false;
      } finally {
        if (scope.isCurrent()) setSavingBio(false);
      }
    },
    [artistId, revision, fail, settle, scope, m],
  );

  const applyLink = useCallback(
    async (preview: ArtistLinkPreviewDTO) => {
      setError(null);
      try {
        await putArtistLink(artistId, { expectedRevision: revision, source: preview.source, externalId: preview.external_id }, newIdempotencyKey());
        await settle();
        return true;
      } catch (cause) {
        fail(cause, m.assignFailed);
        void settle();
        return false;
      }
    },
    [artistId, revision, fail, settle, m],
  );

  const decideCandidates = useCallback(
    async (exceptionIds: readonly string[], decision: "accept" | "decline") => {
      setError(null);
      setDeciding(true);
      try {
        for (const id of exceptionIds) await decideArtistCandidate(id, decision);
        await settle();
        return true;
      } catch (cause) {
        fail(cause, decision === "accept" ? m.acceptFailed : m.rejectFailed);
        void settle();
        return false;
      } finally {
        if (scope.isCurrent()) setDeciding(false);
      }
    },
    [fail, settle, scope, m],
  );

  const settleModel = useCallback(() => void refresh(), [refresh]);
  const startModelFailed = useCallback((cause: unknown) => fail(cause, m.startModelFailed), [fail, m]);
  const queryClient = useQueryClient();
  const [startingWebSearch, setStartingWebSearch] = useState(false);
  const startWebSearch = useCallback(async () => {
    setError(null);
    setStartingWebSearch(true);
    try {
      const response = await startArtistWebSearch(artistId);
      if (scope.isCurrent()) queryClient.setQueryData(artistsKeys.webSearch(generation, artistId), response);
      return true;
    } catch (cause) {
      fail(cause, m.startSearchFailed);
      return false;
    } finally {
      if (scope.isCurrent()) setStartingWebSearch(false);
    }
  }, [artistId, fail, generation, queryClient, scope, m]);

  const descriptionModel = useDescriptionModel({
    queryKey: artistsKeys.descriptionModel(generation, artistId),
    fetch: (signal) => fetchArtistDescriptionModel(artistId, signal),
    start: () => {
      setError(null);
      return startArtistDescriptionModel(artistId);
    },
    onSettled: settleModel,
    onStartFailed: startModelFailed,
  });

  const hidden = {
    image: submitted.image || pendingReject?.field === "image",
    bio: submitted.bio || pendingReject?.field === "bio",
  };
  return {
    upload,
    uploadImage,
    saveBio,
    savingBio,
    reject,
    undoReject,
    pendingReject,
    hidden,
    applyLink,
    webSearch: webSearch.data ?? null,
    decideCandidates,
    deciding,
    startWebSearch,
    startingWebSearch,
    descriptionModel,
    error,
    dismissError: () => setError(null),
  };
}
