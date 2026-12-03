import { fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { formatDate } from "../../../shared/lib/time";
import { NATIVE_SEARCH, type StepItem } from "../run/reduce";
import { Citations } from "./sources";
import { formatClock, RunProgress, Steps } from "./steps";

function item(callId: string, name: string, overrides: Partial<StepItem> = {}): StepItem {
  return { callId, name, input: {}, status: "succeeded", output: {}, errorCode: null, durationMs: 1_000, executed: true, textsBefore: 0, ...overrides };
}

describe("过程摘要", () => {
  it("只有只读工具：查了 N 处资料", () => {
    render(<Steps items={[item("c1", "list_albums"), item("c2", "get_playback")]} live={false} elapsedMs={2_000} />);
    expect(screen.getByText(/^查了 2 处资料，用时 .+$/)).toBeTruthy();
  });

  it("只统计只读调用，收起时两类改动各占一行，已放进方案的调用只留在展开的过程里", () => {
    const writes = [
      item("play", "control_playback", { input: { action: "pause" } }),
      item("edit", "interface_write", { label: "修改自定义字段", write: true, status: "failed", errorCode: "invalid_input" }),
      item("plan", "correct_release"),
    ];
    const placed = new Set(["plan"]);
    const { rerender } = render(<Steps items={[item("read", "get_playback"), ...writes]} placed={placed} live={false} elapsedMs={1_000} />);
    const summary = screen.getByText(/^查了 1 处资料，用时 .+$/);
    expect(summary.closest("details")?.hasAttribute("open")).toBe(false);
    const rows = screen.getAllByRole("listitem").filter((row) => row.closest("details") === null);
    expect(rows).toHaveLength(2);
    expect(rows[0]?.textContent).toContain("控制播放");
    expect(rows[1]?.textContent).toContain("修改自定义字段");
    expect(rows[1]?.dataset["status"]).toBe("failed");
    expect(screen.getByText("修正专辑信息").closest("details")?.hasAttribute("open")).toBe(false);

    rerender(<Steps items={writes} placed={placed} live={false} elapsedMs={1_000} />);
    expect(screen.getByText(/^用时 .+$/).closest("summary")).toBeTruthy();
  });

  it("改动类工具没有执行（token_limit）时仍是查了 N 处资料", () => {
    render(<Steps items={[item("c1", "list_playlists"), item("c2", "create_playlist", { status: "failed", errorCode: "token_limit", durationMs: null, executed: false })]} live={false} elapsedMs={1_000} />);
    expect(screen.getByText(/^查了 1 处资料，用时 .+$/)).toBeTruthy();
  });
});

describe("联网搜索的条目与来源（C8）", () => {
  it.each(["source_unavailable", "musicbrainz_retry_pending", "musicbrainz_retry_failed"])("MusicBrainz 查询失败时在当前步骤和历史里说明能再查（%s）", (errorCode) => {
    const input = { entity: "release", mbid: "00000000-0000-4000-8000-000000000002", include: ["media", "labels"] };
    const failed = item("m1", "get_music_metadata", {
      input, status: "failed", errorCode, output: { retry_at: "2026-11-16T12:15:00Z" },
    });
    const { rerender } = render(<Steps items={[failed]} live={true} />);
    expect(screen.getByText(`版本 ${input.mbid} · 各碟曲表、厂牌`)).toBeTruthy();
    expect(screen.getByText("这次没查完，需要时可以再查")).toBeTruthy();

    rerender(<Steps items={[failed]} live={false} elapsedMs={1_000} />);
    expect(screen.getByText(/^查了 1 处资料，用时 .+$/).closest("summary")).toBeTruthy();
    expect(screen.getByText("这次没查完，需要时可以再查")).toBeTruthy();
    expect(screen.queryByText(/补查/)).toBeNull();
  });

  it("以前查回的 MusicBrainz 资料保留原始日期和版本链接", () => {
    const input = { entity: "release", mbid: "00000000-0000-4000-8000-000000000002", include: ["media", "labels"] };
    const fetched = "2026-11-15T10:20:00Z";
    const completed = item("m1", "get_music_metadata", {
      input, output: { metadata: { mbid: input.mbid, title: "合成专辑", date: "1995", country: "HK" }, retried: true, from_cache: true, fetched_at: fetched },
    });
    render(<Steps items={[completed]} live={false} />);
    expect(screen.getByText("合成专辑 · 各碟曲表、厂牌")).toBeTruthy();
    expect(screen.getByText(`补查完成 · 使用 ${formatDate(fetched)} 保存的资料`)).toBeTruthy();
    expect(screen.getByText("合成专辑 · 1995 · HK").closest("a")?.href).toBe(`https://musicbrainz.org/release/${input.mbid}`);
  });

  it("搜索条目列出结果的标题与域名；标题为空时用域名，只有 http、https 是链接；标题按文字显示", () => {
    const output = { results: [{ title: "<b>Bayreuth</b>", url: "https://www.example.org/a?x=1" }, { title: "", url: "https://b.example.com/" }, { title: "危险", url: "javascript:alert(1)" }] };
    render(<Steps items={[item("s1", NATIVE_SEARCH, { input: { q: "贝九 1951" }, output, durationMs: null })]} live={true} />);
    expect(screen.getByText("联网搜索（模型自带）")).toBeTruthy();
    expect(screen.getByText("贝九 1951")).toBeTruthy();
    const list = screen.getByRole("list", { name: "联网搜索（模型自带）的结果" });
    const links = Array.from(list.querySelectorAll("a"));
    expect(links.map((link) => [link.textContent, link.getAttribute("href"), link.getAttribute("target"), link.getAttribute("rel")])).toEqual([
      ["<b>Bayreuth</b>", "https://www.example.org/a?x=1", "_blank", "noopener noreferrer"],
      ["b.example.com", "https://b.example.com/", "_blank", "noopener noreferrer"],
    ]);
    expect(list.textContent).toContain("example.org");
    expect(list.textContent).toContain("危险");
    expect(list.querySelector("b")).toBeNull();
  });

  it("搜索失败时写原因，不列结果", () => {
    render(<Steps items={[item("s2", "web_search", { input: { q: "q" }, status: "failed", errorCode: "search_quota_exceeded", output: { code: "search_quota_exceeded" } })]} live={true} />);
    expect(screen.getByText("搜索额度用完了")).toBeTruthy();
    expect(screen.queryByRole("list", { name: "联网搜索的结果" })).toBeNull();
  });

  it("回答下面的来源：没有可显示的来源时整块不出现", () => {
    const { rerender } = render(<Citations citations={[{ url: "https://example.org/a", title: "第一篇" }, { url: "https://c.example.net/", title: "" }]} />);
    const list = screen.getByRole("list", { name: "来源" });
    expect(within(list).getByRole("link", { name: "来源 1：第一篇，example.org" }).textContent).toBe("1example.org");
    expect(within(list).getByRole("link", { name: "来源 2：c.example.net，c.example.net" }).textContent).toBe("2c.example.net");
    rerender(<Citations citations={[{ url: "data:text/html,x", title: "" }]} />);
    expect(screen.queryByRole("list", { name: "来源" })).toBeNull();
  });

  it("来源超过三个时显示 +N，点开可按顺序查看全部来源", async () => {
    const citations = Array.from({ length: 5 }, (_, index) => ({ url: `https://example.org/${index}`, title: `合成资料 ${index + 1}` }));
    render(<Citations citations={citations} />);
    const chips = within(screen.getByRole("list", { name: "来源" }));
    expect(chips.getAllByRole("link")).toHaveLength(3);
    const more = chips.getByRole("button", { name: "还有 2 个来源" });
    expect(more.textContent).toBe("+2");
    expect(screen.queryByRole("list", { name: "全部来源" })).toBeNull();
    await userEvent.click(more);
    expect(more.getAttribute("aria-expanded")).toBe("true");
    const all = within(screen.getByRole("list", { name: "全部来源" }));
    expect(all.getAllByRole("link").map((link) => [link.textContent, link.getAttribute("href")])).toEqual(citations.map(({ title, url }) => [title, url]));
    expect(all.getAllByText("example.org")).toHaveLength(5);
    await userEvent.click(chips.getByRole("button", { name: "收起来源" }));
    expect(screen.queryByRole("list", { name: "全部来源" })).toBeNull();
  });
});

describe("读过图片的步骤显示缩略图", () => {
  const rootId = "00000000-0000-4000-8000-000000000001";

  it("内嵌封面：指向缩略图接口，alt 写文件名；加载失败后不显示", () => {
    const output = { path: "A/01 甲.flac", type: "audio", image: { root_id: rootId, path: "A/01 甲.flac", source: "embedded", format: "jpeg", width: 1200, height: 1200, sha256: "x", attached: false } };
    render(<Steps items={[item("c1", "read_library_file", { input: { root_id: rootId, path: "A/01 甲.flac" }, output })]} live={true} />);
    const img = screen.getByRole("img", { name: "01 甲.flac 的内嵌封面" });
    expect(img.getAttribute("src")).toBe(`/api/v1/library-roots/${rootId}/image?path=${encodeURIComponent("A/01 甲.flac")}`);
    fireEvent.error(img);
    expect(screen.queryByRole("img")).toBeNull();
  });

  it("没有图片、没成功或其他工具不显示", () => {
    const image = { root_id: rootId, path: "A/cover.jpg", source: "folder" };
    render(
      <Steps
        items={[
          item("c1", "read_library_file", { output: { path: "A/a.cue", type: "text" } }),
          item("c2", "read_library_file", { status: "running", output: { image } }),
          item("c3", "list_albums", { output: { image } }),
        ]}
        live={true}
      />,
    );
    expect(screen.queryByRole("img")).toBeNull();
  });
});

it("用时是回合的实际等待时间；什么都没执行、只有等确认的修改时不写用时", () => {
  const { rerender } = render(<Steps items={[item("c1", "list_albums", { durationMs: 90_000 })]} live={false} elapsedMs={3_000} />);
  expect(screen.getByText(/^查了 1 处资料，用时 .+$/)).toBeTruthy();
  rerender(<Steps items={[item("c1", "correct_release", { status: "awaiting_confirmation", executed: false, durationMs: null })]} live={false} elapsedMs={3_000} />);
  expect(screen.getByText("1 项修改等你确认")).toBeTruthy();
});

it("进行中的进度：第几步与从开始时间算起的用时（m:ss，超过一小时 h:mm:ss）；没有开始时间时只写第几步", () => {
  expect(formatClock(65_000)).toBe("1:05");
  expect(formatClock(3_725_000)).toBe("1:02:05");
  expect(formatClock(-5)).toBe("0:00");
  const { rerender } = render(<RunProgress step={0} startedAt={null} />);
  expect(screen.getByText("第 1 步")).toBeTruthy();
  rerender(<RunProgress step={3} startedAt={new Date(Date.now() - 65_000).toISOString()} />);
  expect(screen.getByText(/^第 3 步，已用 \d+:[0-5]\d$/)).toBeTruthy();
});
