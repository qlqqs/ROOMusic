import { useMutation, useQueryClient } from "@tanstack/react-query";
import { type ApiResponse, failureOf, isHttpFailure, isOutcomeUncertain } from "../../../shared/api";
import { useViewerScope } from "../../auth";
import type { FavoriteKind, FavoriteLookupDTO } from "../api/decoders";
import { setFavorite } from "../api/favorites";
import { personalKeys } from "../query-keys";
import { usePersonalNotify } from "../sync";
import { markUnconfirmed, unconfirmedKey } from "../unconfirmed-favorites";
import { messagesFor } from "../../../shared/i18n";
import { personalMessages } from "../messages";

/** 已缓存的一份批量状态：响应加上这次读取开始时的序号（见 unconfirmed-favorites）。 */
export type CachedLookup = ApiResponse<FavoriteLookupDTO> & { startedTick: number };

/** 把一份批量状态里的一个目标改成确定的值，其他目标不动。 */
export function patchLookup(lookup: FavoriteLookupDTO, kind: FavoriteKind, id: string, favorited: boolean): FavoriteLookupDTO {
  const target = id.toLowerCase();
  if (kind === "track") {
    return { ...lookup, tracks: lookup.tracks.map((track) => (track.track_id.toLowerCase() === target ? { ...track, favorited } : track)) };
  }
  if (kind === "artist") {
    // 按输入的 ID 或它现在对应的艺人匹配：合并过的旧 ID 与现在的 ID 是同一位。
    const matches = (artist: FavoriteLookupDTO["artists"][number]) => artist.artist_id.toLowerCase() === target || artist.resolved_artist_id?.toLowerCase() === target;
    return { ...lookup, artists: lookup.artists.map((artist) => (matches(artist) ? { ...artist, favorited } : artist)) };
  }
  return { ...lookup, albums: lookup.albums.map((album) => (album.group_id.toLowerCase() === target ? { ...album, favorited } : album)) };
}

export type FavoriteToggleFailure = { favorited: boolean; uncertain: boolean; gone: boolean; preparing: boolean };

function failureOfToggle(error: unknown, favorited: boolean): FavoriteToggleFailure {
  const failure = failureOf(error);
  return { favorited, uncertain: isOutcomeUncertain(failure), gone: isHttpFailure(failure, 404), preparing: isHttpFailure(failure, 409, "artist_catalog_not_ready") };
}

/** 切换失败时心形旁边的一句话。 */
export function favoriteFailureText({ favorited, uncertain, gone, preparing }: FavoriteToggleFailure): string {
  const m = messagesFor(personalMessages);
  if (uncertain) return m.favoriteUncertain;
  if (gone) return m.itemGone;
  if (preparing) return m.artistsPreparing;
  return favorited ? m.favoriteFailed : m.unfavoriteFailed;
}

/**
 * 结果不确定时的那句话，随重读的进展变化：重读中（只有发起切换的位置说）、重读失败（每个位置都说，waiting）、确认之后清掉。
 * null 表示与结果不确定无关，由普通的失败文案决定。心形与它的菜单项版本共用。
 */
export function uncertainFavoriteText(unconfirmed: boolean, waiting: boolean, failure: FavoriteToggleFailure | null): string | null {
  const m = messagesFor(personalMessages);
  if (unconfirmed) return waiting ? m.favoriteUnconfirmed : failure?.uncertain === true ? favoriteFailureText(failure) : "";
  return failure?.uncertain === true ? "" : null;
}

/**
 * 切换一个目标的收藏。进行中的目标值由 FavoriteStatusScope 叠加显示（乐观），失败后自然回到服务端的状态；
 * 成功后只确认这一个目标（修补每一份已缓存的批量状态），再让收藏的全部查询失效，由服务端的状态收敛。
 * 同一目标的切换共用一个写操作键，范围据此在进行中禁止再次切换。
 */
export function useFavoriteToggle(kind: FavoriteKind, id: string) {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const { generation } = scope;
  const notify = usePersonalNotify();
  const mutation = useMutation({
    mutationKey: personalKeys.favoriteToggle(generation, kind, id),
    mutationFn: (favorited: boolean) => setFavorite(kind, id, favorited),
    onSuccess: (response) => {
      queryClient.setQueriesData<CachedLookup>({ queryKey: personalKeys.favoriteLookups(generation) }, (previous) =>
        previous === undefined ? previous : { ...previous, data: patchLookup(previous.data, kind, id, response.data.favorited) },
      );
      notify("favorites");
    },
    onError: (error) => {
      // 结果不确定：在重新读到确定的状态之前，所有位置的这个目标都不能再切换。先标记，再由 onSettled 让批量状态重新读取。
      if (isOutcomeUncertain(failureOf(error))) markUnconfirmed(queryClient, unconfirmedKey(generation, kind, id));
    },
    onSettled: () => void queryClient.invalidateQueries({ queryKey: personalKeys.favorites(generation) }),
  });
  const failure: FavoriteToggleFailure | null = mutation.status === "error" && typeof mutation.variables === "boolean" ? failureOfToggle(mutation.error, mutation.variables) : null;
  return {
    /** onFailed 只在发起时的会话仍是当前会话时调用。 */
    toggle: (favorited: boolean, callbacks?: { onFailed?: (failure: FavoriteToggleFailure) => void }) =>
      mutation.mutate(favorited, {
        onError: (error) => {
          if (scope.isCurrent()) callbacks?.onFailed?.(failureOfToggle(error, favorited));
        },
      }),
    failure,
  };
}
