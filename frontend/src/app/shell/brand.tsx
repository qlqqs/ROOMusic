import { Link } from "@tanstack/react-router";
import { useViewerScope } from "../../features/auth";
import { useBuildInfo } from "../../features/system";
import { useTooltip } from "../../shared/ui";
import { BrandMark } from "../brand/brand-mark";
import styles from "./brand.module.css";

/** 品牌标志；管理员在它旁边另见当前版本（版本接口只对管理员开放）。 */
export function Brand({ onNavigate }: { onNavigate?: () => void }) {
  const { viewer } = useViewerScope();
  return (
    <span className={styles.row}>
      <Link to="/" className={styles.brand} onClick={onNavigate} aria-label="ROOMusic 概览">
        <BrandMark />
      </Link>
      {viewer.role === "admin" ? <VersionTag onNavigate={onNavigate} /> : null}
    </span>
  );
}

/** 版本标签：读到前和读取失败时不占位；开发构建没有版本号，显示 dev。点开是“设置 › 关于”。 */
function VersionTag({ onNavigate }: { onNavigate: (() => void) | undefined }) {
  const build = useBuildInfo();
  const version = build.data?.version;
  const label = version === undefined ? null : version === null ? "dev" : `v${version}`;
  const tip = useTooltip(label === null ? undefined : "关于");
  if (label === null) return null;
  return (
    <>
      <Link
        to="/settings/about"
        className={styles.version}
        onClick={onNavigate}
        aria-label={version === null ? "开发版本，关于" : `版本 ${version}，关于`}
        {...tip.triggerProps}
      >
        {label}
      </Link>
      {tip.tooltip}
    </>
  );
}
