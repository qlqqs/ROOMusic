import { describe, expect, it } from "vitest";
import { groupRoute } from "./model";

describe("编组同步方式", () => {
  it.each([
    { protocols: ["slimproto", "airplay", "sonos"], route: "sonos" },
    { protocols: ["slimproto", "airplay"], route: "airplay" },
    { protocols: ["other", "slimproto"], route: "slimproto" },
    { protocols: ["other"], route: null },
    { protocols: [], route: null },
  ])("从 $protocols 中选出 $route", ({ protocols, route }) => {
    expect(groupRoute(protocols)).toBe(route);
  });
});
