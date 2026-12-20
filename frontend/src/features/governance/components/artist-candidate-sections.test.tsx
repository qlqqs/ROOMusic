import { render, screen, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { sampleBody } from "../../../test/api-samples";
import { decodeArtistCandidatePage, type WebIdentityDTO } from "../api/decoders";
import { WebIdentityItem } from "./artist-candidate-sections";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children }: { children: ReactNode }) => <a href="/artists/x">{children}</a>,
}));

/** 样本里第一条“网页查到的身份”，换上给定的引用。 */
function identityWith(citations: WebIdentityDTO["citations"]): WebIdentityDTO {
  const page = decodeArtistCandidatePage(sampleBody("governance/artist-candidates-identity"));
  for (const item of page.items) {
    if (item.kind === "identity" && item.identity.kind === "resolve_artist_identity") return { ...item.identity, citations };
  }
  throw new Error("样本里没有网页身份");
}

describe("网页查到的身份：引用链接", () => {
  it("只有 http(s) 地址渲染成链接；javascript: 等不安全地址只显示文字", () => {
    const identity = identityWith([
      { url: "javascript:alert(1)", title: "脚本链接" },
      { url: "data:text/html,<p>x</p>", title: "" },
      { url: "https://artists.example.org/profile", title: "演出名录" },
      { url: "http://artists.example.org/program", title: "" },
    ]);
    render(<ul><WebIdentityItem identity={identity} busy={false} decided={null} onDecide={() => undefined} /></ul>);
    const reasons = screen.getByText(identity.note).closest("ul");
    if (reasons === null) throw new Error("没有理由列表");
    const list = within(reasons);
    expect(list.getByText("脚本链接").closest("a")).toBeNull();
    expect(list.getByText("data:text/html,<p>x</p>").closest("a")).toBeNull();
    expect(list.getByRole("link", { name: "演出名录" }).getAttribute("href")).toBe("https://artists.example.org/profile");
    expect(list.getByRole("link", { name: "http://artists.example.org/program" }).getAttribute("href")).toBe("http://artists.example.org/program");
    expect(list.getAllByRole("link")).toHaveLength(2);
    expect(reasons.querySelector('a[href^="javascript:"], a[href^="data:"]')).toBeNull();
  });
});
