import { BrandMark } from "../brand/brand-mark";
import { VisuallyHidden } from "../../shared/ui";
import styles from "./splash.module.css";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 启动时确认会话期间的占位：不画成空界面，也不闪出登录页。 */
export function Splash() {
  const m = useMessages(routeMessages);
  return (
    <div className={styles.splash} role="status">
      <p className={styles.brand}><BrandMark /></p>
      <VisuallyHidden>{m.loading}</VisuallyHidden>
    </div>
  );
}
