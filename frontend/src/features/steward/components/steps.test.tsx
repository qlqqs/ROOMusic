import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { formatDate, formatDateTime } from "../../../shared/lib/time";
import { NATIVE_SEARCH, type StepItem } from "../run/reduce";
import { Citations } from "./sources";
import { Steps } from "./steps";

function item(callId: string, name: string, overrides: Partial<StepItem> = {}): StepItem {
  return { callId, name, input: {}, status: "succeeded", output: {}, errorCode: null, durationMs: 1_000, executed: true, textsBefore: 0, ...overrides };
}

describe("过程摘要", () => {
  it("只有只读工具：查了 N 处资料", () => {
    render(<Steps items={[item("c1", "list_albums"), item("c2", "get_playback")]} live={false} />);
    expect(screen.getByText("查了 2 处资料，用时 2 秒")).toBeTruthy();
  });

  it("执行过改动类工具：做了 N 步", () => {
    render(<Steps items={[item("c1", "get_playback"), item("c2", "control_playback", { durationMs: null })]} live={false} />);
    expect(screen.getByText("做了 2 步，用时 1 秒")).toBeTruthy();
  });

  it("改动类工具没有执行（token_limit）时仍是查了 N 处资料", () => {
    render(<Steps items={[item("c1", "list_playlists"), item("c2", "create_playlist", { status: "failed", errorCode: "token_limit", durationMs: null, executed: false })]} live={false} />);
    expect(screen.getByText("查了 1 处资料，用时 1 秒")).toBeTruthy();
  });
});

describe("联网搜索的条目与来源（C8）", () => {
  it("MusicBrainz 待补查时显示条目、字段和时间，补查结束后更新折叠摘要", () => {
    const at = "2026-11-16T12:15:00Z";
    const fetched = "2026-11-15T10:20:00Z";
    const input = { entity: "release", mbid: "00000000-0000-4000-8000-000000000002", include: ["media", "labels"] };
    const pending = item("m1", "get_music_metadata", {
      input, status: "failed", errorCode: "musicbrainz_retry_pending", output: { retry_at: at },
    });
    const { rerender } = render(<Steps items={[pending]} live={true} />);
    expect(screen.getByText(`版本 ${input.mbid} · 各碟曲表、厂牌`)).toBeTruthy();
    expect(screen.getByText(`预计 ${formatDateTime(at)} 补查`)).toBeTruthy();

    rerender(<Steps items={[pending]} live={false} />);
    expect(screen.getByText(/1 项待补查/).closest("summary")?.textContent).toContain(`下次补查时间 ${formatDateTime(at)}`);
    const completed = item("m1", "get_music_metadata", {
      input, output: { metadata: { mbid: input.mbid, title: "合成专辑", date: "1995", country: "HK" }, retried: true, from_cache: true, fetched_at: fetched },
    });
    rerender(<Steps items={[completed]} live={false} />);
    expect(screen.getByText(/1 项已补查/).closest("summary")).toBeTruthy();
    expect(screen.getByText("合成专辑 · 各碟曲表、厂牌")).toBeTruthy();
    expect(screen.getByText(`补查完成 · 使用 ${formatDate(fetched)} 保存的资料`)).toBeTruthy();
    expect(screen.getByText("合成专辑 · 1995 · HK").closest("a")?.href).toBe(`https://musicbrainz.org/release/${input.mbid}`);

    rerender(<Steps items={[{ ...pending, errorCode: "musicbrainz_retry_failed", output: {} }]} live={false} />);
    expect(screen.getByText(/1 项补查后仍待核实/).closest("summary")).toBeTruthy();
    expect(screen.getByText("自动补查已结束，资料仍待核实")).toBeTruthy();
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
    expect(Array.from(list.querySelectorAll("a")).map((link) => link.textContent)).toEqual(["第一篇", "c.example.net"]);
    rerender(<Citations citations={[{ url: "data:text/html,x", title: "" }]} />);
    expect(screen.queryByText("来源")).toBeNull();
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
