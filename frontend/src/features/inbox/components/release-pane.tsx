import { Link } from "@tanstack/react-router";
import { ExternalLink } from "lucide-react";
import type { ReactNode } from "react";
import { failureOf, isHttpFailure } from "../../../shared/api";
import { formatDateTime } from "../../../shared/lib/time";
import { IconLink, Notice, QueryContent, Skeleton, StatusTag } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import { albumArtistOf, Cover } from "../../catalog";
import { RecheckButton, ReleaseCorrections, ReleaseRelaxedMatch, SourcePills, sourcesVerdict, SourceTable, useReleaseMatchResults } from "../../curation";
import {
  ArtworkIssueSection,
  CorrectionShelvedSection,
  FieldsSection,
  GroupingSection,
  MissingTracksSection,
  RecoveryAction,
  ReviewAction,
  useFieldIssueActions,
  useReleaseIssues,
  type ReleaseCommands,
  type ReleaseIssuesDTO,
} from "../../governance";
import type { DoneMarkDTO, ReleaseInboxItemDTO } from "../api/decoders";
import { doneCategoryIcons, doneCategoryLabels, HandlerIcon, handlerName } from "./inbox-marks";
import { PluginDataSection } from "./plugin-data";
import styles from "./release-pane.module.css";
import { useMessages } from "../../../shared/i18n";
import { inboxMessages } from "../messages";

type ReleasePaneProps = {
  releaseId: string;
  view: "open" | "done";
  /** 列表里的这一项（深链接进来、不在当前页时没有）：带待处理的类别与已处理的处理者。 */
  item: ReleaseInboxItemDTO | undefined;
  commands: ReleaseCommands;
  refresh: () => Promise<unknown>;
};

/** 已处理的一类：处理者图标、谁、什么时候、做了什么。 */
function HandledLine({ mark }: { mark: DoneMarkDTO }) {
  const { viewer } = useViewerScope();
  return (
    <p className={styles.handled}>
      <span className={styles.handledIcon} aria-hidden="true">
        <HandlerIcon by={mark.by} />
      </span>
      <span>
        <b>{handlerName(mark.by, viewer.id)}</b> · {formatDateTime(mark.at)}
      </span>
      <StatusTag tone="outline" icon={doneCategoryIcons[mark.category]}>
        {doneCategoryLabels[mark.category]}
      </StatusTag>
    </p>
  );
}

function ReleaseHeader({ data, extra, actions }: { data: ReleaseIssuesDTO; extra: ReactNode; actions: ReactNode }) {
  const m = useMessages(inboxMessages);
  const { release } = data;
  return (
    <header className={styles.header}>
      <span className={styles.cover} aria-hidden="true">
        <Cover artwork={release.artwork} title={release.title} variant="card" />
      </span>
      <div className={styles.headText}>
        <h2 className={styles.title}>{release.title}</h2>
        <p className={styles.artist}>{albumArtistOf(release)}</p>
        <p className={styles.meta}>
          {data.edition === null ? null : <span>{data.edition}</span>}
          {extra}
        </p>
      </div>
      <div className={styles.headActions}>
        <IconLink
          label={m.openAlbum}
          icon={<ExternalLink size={16} />}
          renderLink={(props) => <Link to="/albums/$groupId" params={{ groupId: data.group_id }} search={{ release: release.id }} {...props} />}
        />
        {actions}
      </div>
    </header>
  );
}

function ReleaseBody({ data, view, item, commands, refresh }: { data: ReleaseIssuesDTO } & Omit<ReleasePaneProps, "releaseId">) {
  const matches = useReleaseMatchResults(data.release_id);
  const release = { release_id: data.release_id, revision: data.revision, title: data.release.title };
  const fieldActions = useFieldIssueActions({ release, commands, refresh });
  const refreshVoid = () => void refresh();
  const wanted = view === "open" ? "open" : "reviewed";
  const unidentifiedOpen = data.unidentified?.status === "open";
  const fields = data.fields.filter((field) => field.kind !== "plugin_unverified" && (view === "open" || field.status === "reviewed"));
  // 插件资料保留之后就不再是待处理（与归组、缺失曲目一样离开详情）；已处理视图里列出保留过的。
  const pluginFields = data.fields.filter((field) => field.kind === "plugin_unverified" && field.status === wanted);
  const matchData = matches.data;
  const done = view === "done" ? (item?.done ?? []) : [];
  const ignored = done.some((mark) => mark.category === "ignored");
  // 外部来源区块只在有要你决定的事时出现：列表里标了外部来源、线索不足，或者还没有任何来源认出；已处理里是忽略过的。
  const showSources =
    matchData !== undefined &&
    (view === "open" ? item?.open?.source != null || unidentifiedOpen || sourcesVerdict(matchData, unidentifiedOpen) !== "matched" : ignored);
  const reviewAction = (subject: Parameters<typeof ReviewAction>[0]["subject"]) => <ReviewAction subject={subject} release={release} commands={commands} />;
  const recoveryAction = (issue: "unidentified" | "correction_shelved") => <RecoveryAction releaseId={data.release_id} issue={issue} />;
  return (
    <article className={styles.pane} aria-label={data.release.title}>
      <ReleaseHeader
        data={data}
        extra={matchData === undefined ? null : <SourcePills data={matchData} unidentified={unidentifiedOpen} />}
        actions={
          <>
            <RecheckButton releaseId={data.release_id} />
            {fieldActions.header}
          </>
        }
      />
      {done.length === 0 ? null : (
        <div className={styles.handledList}>
          {done.map((mark) => (
            <HandledLine key={mark.category} mark={mark} />
          ))}
        </div>
      )}
      {showSources ? <SourceTable releaseId={data.release_id} data={matchData} unidentified={unidentifiedOpen} refresh={refreshVoid} /> : null}
      {fields.length === 0 ? null : <FieldsSection fields={fields} renderFieldAction={fieldActions.field} renderReviewAction={reviewAction} />}
      {(data.artwork_unselected ?? data.artwork_missing)?.status === wanted ? <ArtworkIssueSection data={data} renderReviewAction={reviewAction} /> : null}
      {pluginFields.length === 0 ? null : <PluginDataSection fields={pluginFields} release={data.release} revision={data.revision} commands={commands} refresh={refresh} />}
      {data.grouping === null || data.grouping.status !== wanted ? null : <GroupingSection grouping={data.grouping} renderReviewAction={reviewAction} />}
      {data.missing_tracks === null || data.missing_tracks.status !== wanted ? null : <MissingTracksSection missing={data.missing_tracks} renderReviewAction={reviewAction} />}
      {data.correction_shelved === null || data.correction_shelved.status !== wanted ? null : (
        <CorrectionShelvedSection issue={data.correction_shelved} renderReviewAction={reviewAction} renderRecoveryAction={recoveryAction} />
      )}
      {done.some((mark) => mark.category === "relaxed") ? <ReleaseRelaxedMatch releaseId={data.release_id} refresh={refreshVoid} /> : null}
      {done.some((mark) => mark.category === "corrected") ? <ReleaseCorrections releaseId={data.release_id} refresh={refreshVoid} /> : null}
      {fieldActions.dialog}
    </article>
  );
}

/**
 * 待处理页的专辑详情：头部（封面、标题、艺人、各来源状态、打开专辑页、重新查询、编辑发行信息），然后依次是外部来源对照、需要核对的字段、
 * 插件给的资料、归组、缺失曲目与修正搁置。已处理里先列出各类的处理者，再给出复核与撤销：已核对的各项、忽略过的来源、放宽匹配与模型修正。
 */
export function ReleasePane({ releaseId, ...props }: ReleasePaneProps) {
  const m = useMessages(inboxMessages);
  const issues = useReleaseIssues(releaseId);
  if (issues.status === "error" && isHttpFailure(failureOf(issues.error), 404, "not_found")) {
    return <Notice tone="warning">{m.releaseGone}</Notice>;
  }
  return (
    <QueryContent query={issues} loading={<Skeleton label={m.loadingAlbum} lines={6} />}>
      {(data) => <ReleaseBody data={data} {...props} />}
    </QueryContent>
  );
}
