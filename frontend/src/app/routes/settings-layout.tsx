import { Link, Outlet, useLocation } from "@tanstack/react-router";
import { useEffect, useId, useRef } from "react";
import { useViewerScope } from "../../features/auth";
import { groupSettingsSections, settingsSectionAt, visibleSettingsSections } from "./settings-sections";
import styles from "./settings-layout.module.css";
import { useScrollFade } from "../../shared/lib/use-scroll-fade";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/**
 * 设置页：≥1024px 左侧分栏（栏首“设置”，管理员栏目在“管理”小标题下），更窄时内容上方一行可横向滑动的胶囊标签（不显示小标题），
 * 两端还有被遮住的标签时那一端渐隐，当前标签滚进视野。
 * 分栏是链接加 aria-current，选择写进地址；扫描详情也算在“扫描目录”下。内容区限宽，扫描目录更宽一些。
 * 布局不渲染 h1：每一栏的内容自带 Page，仍是该页唯一的 h1 与文档标题。权限由各栏路由的 AdminGate 把关，这里只决定列出哪些栏。
 */
export function SettingsLayout() {
  const m = useMessages(routeMessages);
  const { viewer } = useViewerScope();
  const groupId = useId();
  const wide = useLocation({ select: (location) => settingsSectionAt(location.pathname)?.wide === true });
  const pathname = useLocation({ select: (location) => location.pathname });
  const tabs = useScrollEdges(pathname);
  return (
    <div className={styles.settings}>
      <nav aria-label={m.settings} className={styles.nav}>
        <p className={styles.navTitle}>{m.settings}</p>
        <div ref={tabs} className={styles.tabs}>
          {groupSettingsSections(visibleSettingsSections(viewer.role)).map(({ group, sections }, index) => (
            <div key={group ?? ""} className={styles.section}>
              {group === undefined ? null : (
                <p id={`${groupId}-${index}`} className={styles.groupTitle}>
                  {group}
                </p>
              )}
              <ul className={styles.list} aria-labelledby={group === undefined ? undefined : `${groupId}-${index}`}>
                {sections.map((section) => (
                  <li key={section.to}>
                    <Link to={section.to} search={{}} activeOptions={{ includeSearch: false }} className={styles.link}>
                      <section.icon className={styles.icon} size={18} aria-hidden="true" />
                      <span>{section.label}</span>
                    </Link>
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </div>
      </nav>
      <div className={styles.content} data-wide={wide ? "" : undefined}>
        <Outlet />
      </div>
    </div>
  );
}

/**
 * 胶囊标签行的滚动提示：左边还能往回滑时标上 data-fade-start，右边还有标签时标上 data-fade-end，样式据此在那一端渐隐；
 * 换栏目（pathname 变化）时把当前标签滚进视野，排在末尾的“备份”不会只露出一半。宽屏竖排时不溢出，两个标记都不出现。
 */
function useScrollEdges(pathname: string) {
  const ref = useRef<HTMLDivElement>(null);
  useScrollFade(ref);
  useEffect(() => {
    scrollCurrentIntoView(ref.current);
    // 用 Tab 经过标签行时浏览器会把每个标签滚进视野，离开这一行后停在末端；焦点离开时把当前标签滚回来。
    const element = ref.current;
    if (element === null) return;
    const onFocusOut = (event: FocusEvent) => {
      if (event.relatedTarget instanceof Node && element.contains(event.relatedTarget)) return;
      scrollCurrentIntoView(element);
    };
    element.addEventListener("focusout", onFocusOut);
    return () => element.removeEventListener("focusout", onFocusOut);
  }, [pathname]);
  return ref;
}

/** 把当前标签滚到标签行中间；只在这一行里横向滚动，不带动整页。标签行没有溢出时什么也不做。 */
function scrollCurrentIntoView(element: HTMLElement | null) {
  const current = element?.querySelector<HTMLElement>('[aria-current="page"]');
  if (element === null || element === undefined || current === null || current === undefined || element.scrollWidth <= element.clientWidth) return;
  const left = current.getBoundingClientRect().left - element.getBoundingClientRect().left + element.scrollLeft;
  const target = Math.min(Math.max(left - (element.clientWidth - current.offsetWidth) / 2, 0), element.scrollWidth - element.clientWidth);
  element.scrollTo({ left: target });
}
