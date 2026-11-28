import { renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { useStickyItems } from "./use-sticky-items";

const keyOf = (item: { id: string }) => item.id;
const alpha = { id: "a", title: "Alpha" };
const beta = { id: "b", title: "Beta" };
const gamma = { id: "c", title: "Gamma" };
type Props = { items: readonly (typeof alpha)[] | undefined; scope: string; placeholder?: boolean };

describe("useStickyItems", () => {
  it("同一范围重读时保留消失项的位置，更新仍在的项，并把新项加在末尾", () => {
    const initialProps: Props = { items: [alpha, beta], scope: "open|1" };
    const { result, rerender } = renderHook(({ items, scope }: Props) => useStickyItems(items, keyOf, scope), {
      initialProps,
    });
    const updated = { ...beta, title: "Beta Deluxe" };
    rerender({ items: [gamma, updated], scope: "open|1" });
    expect(result.current.map(({ item, done }) => ({ item, done }))).toEqual([
      { item: alpha, done: true },
      { item: updated, done: false },
      { item: gamma, done: false },
    ]);

    rerender({ items: undefined, scope: "open|1" });
    expect(result.current.map(({ done }) => done)).toEqual([true, false, false]);

    rerender({ items: [alpha, updated, gamma], scope: "open|1" });
    expect(result.current.map(({ done }) => done)).toEqual([false, false, false]);
  });

  it("翻页或切换筛选后只显示新范围的数据", () => {
    const initialProps: Props = { items: [alpha], scope: "open|1" };
    const { result, rerender } = renderHook(({ items, scope }: Props) => useStickyItems(items, keyOf, scope), {
      initialProps,
    });
    rerender({ items: [], scope: "open|1" });
    expect(result.current[0]?.done).toBe(true);

    rerender({ items: undefined, scope: "open|2" });
    expect(result.current).toHaveLength(0);
    rerender({ items: [beta], scope: "open|2" });
    expect(result.current.map(({ item }) => item)).toEqual([beta]);

    rerender({ items: [gamma], scope: "reviewed|1" });
    expect(result.current.map(({ item, done }) => ({ item, done }))).toEqual([{ item: gamma, done: false }]);
  });

  it("可显示上一页的占位数据，收到当前页结果后只保留当前页的项", () => {
    const previousPage = [alpha, beta];
    const initialProps: Props = { items: previousPage, scope: "open|1" };
    const { result, rerender } = renderHook(
      ({ items, scope, placeholder }: Props) => useStickyItems(items, keyOf, scope, placeholder),
      { initialProps },
    );

    rerender({ items: previousPage, scope: "open|2", placeholder: true });
    expect(result.current.map(({ item, done }) => ({ item, done }))).toEqual([
      { item: alpha, done: false },
      { item: beta, done: false },
    ]);

    rerender({ items: [gamma], scope: "open|2" });
    expect(result.current.map(({ item, done }) => ({ item, done }))).toEqual([{ item: gamma, done: false }]);
    rerender({ items: [], scope: "open|2" });
    expect(result.current.map(({ item, done }) => ({ item, done }))).toEqual([{ item: gamma, done: true }]);
  });
});
