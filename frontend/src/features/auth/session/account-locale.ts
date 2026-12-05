import { currentLocale, setAccountLocaleSync } from "../../../shared/i18n";
import { putAccountLocale } from "../api/endpoints";
import type { SessionController } from "./session-controller";

/**
 * 账号语言跟着界面语言走：已登录时，切换语言先把解析后的语言存到账号；账号还没有语言时补写一次本设备的界面语言。
 * 管家（含后台运行）按账号语言写回复，各设备的界面语言仍各记各的。返回取消订阅的函数。
 */
export function syncAccountLocale(session: SessionController): () => void {
  let filledFor: string | null = null;
  const apply = () => {
    const state = session.getSnapshot();
    if (state.status !== "authenticated") {
      setAccountLocaleSync(null);
      filledFor = null;
      return;
    }
    setAccountLocaleSync(putAccountLocale);
    if (state.viewer.locale === null && filledFor !== state.viewer.id) {
      filledFor = state.viewer.id;
      void putAccountLocale(currentLocale()).catch(() => undefined);
    }
  };
  apply();
  const stop = session.subscribe(apply);
  return () => {
    stop();
    setAccountLocaleSync(null);
  };
}
