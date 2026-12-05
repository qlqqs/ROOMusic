import { Link } from "@tanstack/react-router";
import { useViewerScope } from "../../features/auth";
import { useBuildInfo, useUpdateCheck } from "../../features/system";
import { BrandMark } from "../brand/brand-mark";
import styles from "./brand.module.css";
import { useMessages } from "../../shared/i18n";
import { shellMessages } from "./messages";

/** 品牌标志；管理员在它旁边另见当前版本（版本接口只对管理员开放）。 */
export function Brand({ onNavigate }: { onNavigate?: () => void }) {
  const m = useMessages(shellMessages);
  const { viewer } = useViewerScope();
  return (
    <span className={styles.row}>
      <Link to="/" className={styles.brand} onClick={onNavigate} aria-label={m.brandHome}>
        <BrandMark />
      </Link>
      {viewer.role === "admin" ? <VersionTag onNavigate={onNavigate} /> : null}
    </span>
  );
}

/**
 * 版本号：跟在字标后面；读到前和读取失败时不占位，开发构建没有版本号时显示 dev。点开是“设置 › 关于”，悬停只加下划线，不弹提示（会挡住字标）。
 * 有新版本时右上角一个金色小圆点，一直显示到升级；新版本号写进读屏名。
 */
function VersionTag({ onNavigate }: { onNavigate: (() => void) | undefined }) {
  const m = useMessages(shellMessages);
  const build = useBuildInfo();
  const update = useUpdateCheck();
  const version = build.data?.version;
  const label = version === undefined ? null : version === null ? "dev" : version;
  if (label === null) return null;
  const latest = update.data?.update_available === true ? update.data.latest_version : null;
  const name = version === null ? m.devVersion : latest === null ? m.versionAbout(label) : m.versionAboutUpdate(label, latest);
  return (
    <Link to="/settings/about" className={styles.versionLink} onClick={onNavigate} aria-label={name}>
      <span className={styles.version}>{label}</span>
      {latest === null ? null : <span className={styles.updateDot} aria-hidden="true" />}
    </Link>
  );
}
