import { isUuid } from "../../shared/lib/ids";
import { DONE_CATEGORIES, OPEN_CATEGORIES, type DoneCategory, type OpenCategory } from "./api/decoders";

/**
 * 待处理页的地址参数：view 缺省为待处理；category 按视图校验；item 是列表项的 key（发行、旧发行或艺人候选）；
 * target 只用于待认领选中的新发行，没有 item 时丢掉。
 */
export type InboxSearch = {
  view?: "done" | undefined;
  category?: OpenCategory | DoneCategory | undefined;
  page?: number | undefined;
  item?: string | undefined;
  target?: string | undefined;
};

const ITEM_KEY = /^(release|claim):[0-9a-f-]{36}$|^artist:[a-z_]+:[^\s]{1,250}$/i;

export function parseInboxSearch(raw: Record<string, unknown>): InboxSearch {
  const view = raw.view === "done" ? ("done" as const) : undefined;
  const categories: readonly string[] = view === "done" ? DONE_CATEGORIES : OPEN_CATEGORIES;
  const category = typeof raw.category === "string" && categories.includes(raw.category) ? (raw.category as OpenCategory | DoneCategory) : undefined;
  const page = typeof raw.page === "number" && Number.isInteger(raw.page) && raw.page > 1 ? raw.page : undefined;
  const item = typeof raw.item === "string" && ITEM_KEY.test(raw.item) ? raw.item : undefined;
  const target = item !== undefined && typeof raw.target === "string" && isUuid(raw.target) ? raw.target : undefined;
  return {
    ...(view === undefined ? {} : { view }),
    ...(category === undefined ? {} : { category }),
    ...(page === undefined ? {} : { page }),
    ...(item === undefined ? {} : { item }),
    ...(target === undefined ? {} : { target }),
  };
}

/** 列表项 key 的构成：发行与旧发行带发行编号。 */
export const releaseItemKey = (releaseId: string) => `release:${releaseId}`;
export const claimItemKey = (releaseId: string) => `claim:${releaseId}`;
