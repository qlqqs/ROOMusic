import { afterEach, describe, expect, it, vi } from "vitest";
import { setLocalePreference } from "../../../shared/i18n";
import { installFakeApi, installFakeSession } from "../../../test/fake-api";
import { syncAccountLocale } from "./account-locale";
import { createSessionController } from "./session-controller";

afterEach(() => {
  vi.restoreAllMocks();
  window.localStorage.clear();
});

async function signedIn(locale: "zh-CN" | "en" | null) {
  const api = installFakeApi();
  const session = installFakeSession(api);
  const account = session.accounts.curator;
  if (account === undefined) throw new Error("缺少替身账号");
  account.locale = locale;
  session.current = "curator";
  const controller = createSessionController({ channel: null });
  const stop = syncAccountLocale(controller);
  await controller.start();
  await vi.waitFor(() => expect(controller.getSnapshot().status).toBe("authenticated"));
  return { api, account, stop };
}

describe("账号语言同步", () => {
  it("账号还没有语言时，登录后补写本设备的界面语言一次", async () => {
    const { api, account, stop } = await signedIn(null);
    await vi.waitFor(() => expect(account.locale).toBe("zh-CN"));
    expect(api.requestsTo("PUT", "/api/v1/auth/me/locale")).toHaveLength(1);
    stop();
  });

  it("账号已有语言时不补写", async () => {
    const { api, stop } = await signedIn("en");
    await Promise.resolve();
    expect(api.requestsTo("PUT", "/api/v1/auth/me/locale")).toHaveLength(0);
    stop();
  });

  it("切换界面语言时先存到账号再重载", async () => {
    const reload = vi.fn();
    vi.spyOn(window, "location", "get").mockReturnValue({ ...window.location, reload });
    const { account, stop } = await signedIn("zh-CN");
    await setLocalePreference("en");
    expect(account.locale).toBe("en");
    expect(reload).toHaveBeenCalledTimes(1);
    stop();
  });
});
