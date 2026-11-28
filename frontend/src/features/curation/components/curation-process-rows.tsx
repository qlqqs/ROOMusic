import { Link } from "@tanstack/react-router";
import { ListRestart, Play } from "lucide-react";
import { useState } from "react";
import { formatCount } from "../../../shared/lib/number";
import { Button, ConfirmDialog, FailureNotice, Notice, QueryContent, SettingRow, Skeleton } from "../../../shared/ui";
import type { CorrectionProgressDTO, CurationProgressDTO } from "../api/decoders";
import { useCurationProgress, useCurationSettings } from "../hooks/use-curation";
import { useRetryCorrections } from "../hooks/use-corrections";
import { useRetryCuration } from "../hooks/use-match-decisions";
import styles from "./curation-sections.module.css";

/**
 * “全库处理”卡片里自动整理的三行，接在扫描后面，按整理链的先后：外部查询（未匹配与有冲突的重新查询）、模型判断（搁置项重新判断）、
 * 模型修正（搁置的目录重新修正；拒绝率过高而暂停时改为“继续修正”）。全库范围的重做只在这里；单张专辑的重新查询与逐项的重试留在各自的位置。
 * 从未打开过自动整理时收成一行，链到“自动整理”标签。
 */
export function CurationProcessRows() {
  const settings = useCurationSettings();
  const progress = useCurationProgress(settings.data);
  const neverEnabled = settings.data !== undefined && !settings.data.enabled && settings.data.enabled_at === null;
  if (neverEnabled) {
    return (
      <SettingRow label="自动整理" description="打开之后，这里可以重新查询外部资料、重新判断和重新修正。" plainLabel>
        <Link to="/settings/library" search={{ tab: "curation" }}>
          去打开
        </Link>
      </SettingRow>
    );
  }
  return (
    <QueryContent query={progress} loading={<Skeleton label="正在加载自动整理的状态" lines={3} />}>
      {(data) => (
        <>
          <QueryRow releases={data.releases} />
          <JudgementRow shelved={data.model.items.shelved} />
          <CorrectionRow correction={data.correction} />
        </>
      )}
    </QueryContent>
  );
}

/** 外部查询：未匹配与有冲突的数目（有冲突链到外部匹配），行尾“重新查询…”先确认张数；范围与后端 recheckEligibleSQL 一致，确定认到版本的不动。 */
function QueryRow({ releases }: { releases: CurationProgressDTO["releases"] }) {
  const [open, setOpen] = useState(false);
  const retry = useRetryCuration();
  const count = releases.recheckable ?? releases.unmatched + releases.conflict;
  const extra = [releases.try_later > 0 ? `等待重试 ${formatCount(releases.try_later)}` : null, releases.query_error > 0 ? `查询出错 ${formatCount(releases.query_error)}` : null].filter((part) => part !== null);
  return (
    <>
      <SettingRow label="外部查询" description="重新查询没匹配上、有冲突和搁置的专辑，以及只认到专辑组或版本拿不准的；确定认到版本的不动。" plainLabel>
        <span className={styles.value}>
          未匹配 {formatCount(releases.unmatched)} ·{" "}
          {releases.conflict > 0 ? <Link to="/matches">有冲突 {formatCount(releases.conflict)}</Link> : "有冲突 0"}
          {extra.length === 0 ? null : ` · ${extra.join(" · ")}`}
        </span>
        <Button icon={<ListRestart size={16} />} disabled={count === 0} onClick={() => { retry.reset(); setOpen(true); }}>
          重新查询…
        </Button>
      </SettingRow>
      <ConfirmDialog
        open={open}
        title="重新查询？"
        confirmLabel="重新查询"
        pending={retry.isPending}
        error={retry.isError ? <FailureNotice error={retry.error} context="write" /> : undefined}
        onCancel={() => setOpen(false)}
        onConfirm={() => retry.mutate("releases", { onSuccess: () => setOpen(false) })}
      >
        <p>将重新查询 {formatCount(count)} 张专辑：没匹配上、有冲突和搁置的，以及只认到专辑组或版本拿不准的。确定认到版本的不动。</p>
      </ConfirmDialog>
      {retry.isSuccess && !open ? <Notice tone="success">已排上重新查询 {formatCount(retry.data.data.count)} 张，结果由后台写回。</Notice> : null}
    </>
  );
}

/** 模型判断：搁置项（模型多次没给出可用结论）的数目，行尾把它们全部放回重新判断；逐项的重试在“自动整理 › 模型判断”的搁置项列表里。 */
function JudgementRow({ shelved }: { shelved: number }) {
  const retry = useRetryCuration();
  return (
    <>
      <SettingRow label="模型判断" plainLabel>
        <span className={styles.value}>{shelved === 0 ? "没有搁置项" : `搁置 ${formatCount(shelved)} 项`}</span>
        <Button icon={<ListRestart size={16} />} busy={retry.isPending} disabled={shelved === 0} onClick={() => retry.mutate("shelved")}>
          重新判断
        </Button>
      </SettingRow>
      {retry.isError ? <FailureNotice error={retry.error} context="write" /> : null}
      {retry.isSuccess ? <Notice tone="success">已放回 {formatCount(retry.data.data.count)} 项，模型稍后重新判断。</Notice> : null}
    </>
  );
}

/** 模型修正：搁置的目录（模型三次都没给出可用结果）；拒绝率过高而暂停时写明原因，按钮改为“继续修正”。两者是同一个请求。 */
function CorrectionRow({ correction }: { correction: CorrectionProgressDTO }) {
  const retry = useRetryCorrections();
  const paused = correction.pause_reason !== null;
  const share = correction.rejection_rate === null ? "" : `（${Math.round(correction.rejection_rate * 100)}%）`;
  const status = paused ? `已暂停：核对时被拒的比例过高${share}` : correction.shelved === 0 ? "没有搁置的目录" : `搁置 ${formatCount(correction.shelved)} 个目录`;
  return (
    <>
      <SettingRow label="模型修正" plainLabel>
        <span className={styles.value}>{status}</span>
        <Button icon={paused ? <Play size={16} /> : <ListRestart size={16} />} busy={retry.isPending} disabled={!paused && correction.shelved === 0} onClick={() => retry.mutate()}>
          {paused ? "继续修正" : "重新修正"}
        </Button>
      </SettingRow>
      {retry.isError ? <FailureNotice error={retry.error} context="write" /> : null}
      {retry.isSuccess ? <Notice tone="success">已放回待修正，模型稍后会重新修正这些目录。</Notice> : null}
    </>
  );
}
