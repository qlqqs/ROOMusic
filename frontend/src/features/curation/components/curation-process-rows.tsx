import { Link } from "@tanstack/react-router";
import { Globe2, PenLine, RotateCw, Scale, Wand2 } from "lucide-react";
import { useState } from "react";
import { formatCount } from "../../../shared/lib/number";
import { Button, ConfirmDialog, FailureNotice, Notice, ProcessRow } from "../../../shared/ui";
import type { CorrectionProgressDTO, CurationProgressDTO } from "../api/decoders";
import { useCurationProgress, useCurationSettings } from "../hooks/use-curation";
import { useRetryCorrections } from "../hooks/use-corrections";
import { useRetryCuration } from "../hooks/use-match-decisions";

/**
 * “全库处理”表里自动整理的三行，接在扫描后面，按整理链的先后：外部查询（重新查询没匹配上、有冲突、搁置的等）、模型判断（搁置项重新判断）、
 * 模型修正（搁置的目录重新修正；拒绝率过高而暂停时改为“继续修正”）。按钮总在，作用写在悬停提示里；没事可做时按钮停用（悬停仍有说明），
 * 现状一栏只写有内容的数目，不写“没有搁置项”之类的话。
 * 全库范围的重做只在这里；单张专辑的重新查询与逐项的重试留在各自的位置。从未打开过自动整理时收成一行，链到“自动整理”标签。
 */
export function CurationProcessRows() {
  const settings = useCurationSettings();
  const progress = useCurationProgress(settings.data);
  const neverEnabled = settings.data !== undefined && !settings.data.enabled && settings.data.enabled_at === null;
  if (neverEnabled) {
    return (
      <ProcessRow
        icon={<Wand2 size={16} />}
        name="自动整理"
        status="没有打开"
        action={
          <Link to="/settings/library" search={{ tab: "curation" }}>
            去打开
          </Link>
        }
      />
    );
  }
  const data = progress.data;
  if (data === undefined) {
    const status = progress.isError ? "无法读取" : "正在读取…";
    const retry = progress.isError ? <Button onClick={() => void progress.refetch()}>重试</Button> : undefined;
    return (
      <>
        <ProcessRow icon={<Globe2 size={16} />} name="外部查询" status={status} action={retry} />
        <ProcessRow icon={<Scale size={16} />} name="模型判断" status={status} />
        <ProcessRow icon={<PenLine size={16} />} name="模型修正" status={status} />
      </>
    );
  }
  return (
    <>
      <QueryRow releases={data.releases} />
      <JudgementRow shelved={data.model.items.shelved} />
      <CorrectionRow correction={data.correction} />
    </>
  );
}

/** 外部查询：未匹配与有冲突的数目（有冲突链到外部匹配）；没有可重查的时“重新查询”停用，确认框写明范围（与后端 recheckEligibleSQL 一致）。 */
function QueryRow({ releases }: { releases: CurationProgressDTO["releases"] }) {
  const [open, setOpen] = useState(false);
  const retry = useRetryCuration();
  const count = releases.recheckable ?? releases.unmatched + releases.conflict;
  const extra = [releases.try_later > 0 ? `等待重试 ${formatCount(releases.try_later)}` : null, releases.query_error > 0 ? `查询出错 ${formatCount(releases.query_error)}` : null].filter((part) => part !== null);
  const status =
    releases.unmatched + releases.conflict + extra.length === 0 ? null : (
      <span>
        未匹配 {formatCount(releases.unmatched)} ·{" "}
        {releases.conflict > 0 ? <Link to="/matches">有冲突 {formatCount(releases.conflict)}</Link> : "有冲突 0"}
        {extra.length === 0 ? null : ` · ${extra.join(" · ")}`}
      </span>
    );
  return (
    <ProcessRow
      icon={<Globe2 size={16} />}
      name="外部查询"
      status={status}
      action={
        <Button
          icon={<RotateCw size={16} />}
          tooltip="重新向外部资料库查询没匹配上、有冲突和搁置的专辑；已经确定匹配的不动"
          disabled={count === 0}
          onClick={() => { retry.reset(); setOpen(true); }}
        >
          重新查询
        </Button>
      }
      feedback={retry.isSuccess && !open ? <Notice tone="success">已排上重新查询 {formatCount(retry.data.data.count)} 张，结果由后台写回。</Notice> : null}
    >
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
    </ProcessRow>
  );
}

/** 模型判断：搁置项（模型多次没给出可用结论）的数目；没有搁置时“重新判断”停用。逐项的重试在“自动整理 › 模型判断”的搁置项列表里。 */
function JudgementRow({ shelved }: { shelved: number }) {
  const retry = useRetryCuration();
  return (
    <ProcessRow
      icon={<Scale size={16} />}
      name="模型判断"
      status={shelved === 0 ? null : `搁置 ${formatCount(shelved)} 项`}
      action={
        <Button
          icon={<RotateCw size={16} />}
          tooltip="模型试了几次都没下结论的项（搁置项）放回去，让模型再判断一次"
          busy={retry.isPending}
          disabled={shelved === 0}
          onClick={() => retry.mutate("shelved")}
        >
          重新判断
        </Button>
      }
      feedback={
        retry.isError ? (
          <FailureNotice error={retry.error} context="write" />
        ) : retry.isSuccess ? (
          <Notice tone="success">已放回 {formatCount(retry.data.data.count)} 项，模型稍后重新判断。</Notice>
        ) : null
      }
    />
  );
}

/** 模型修正：搁置的目录（模型三次都没给出可用结果）；拒绝率过高而暂停时写明原因，按钮是“继续修正”。两者是同一个请求，没事可做时按钮停用。 */
function CorrectionRow({ correction }: { correction: CorrectionProgressDTO }) {
  const retry = useRetryCorrections();
  const paused = correction.pause_reason !== null;
  const share = correction.rejection_rate === null ? "" : `（${Math.round(correction.rejection_rate * 100)}%）`;
  const status = paused ? `已暂停：核对时被拒的比例过高${share}` : correction.shelved === 0 ? null : `搁置 ${formatCount(correction.shelved)} 个目录`;
  return (
    <ProcessRow
      icon={<PenLine size={16} />}
      name="模型修正"
      status={status}
      action={
        <Button
          icon={<RotateCw size={16} />}
          tooltip={
            paused
              ? "模型的修正被核对拒掉太多，已自动暂停；换好整理模型后点这里继续"
              : "模型三次都没修正成功的目录（搁置）放回去，让模型再修正一次"
          }
          busy={retry.isPending}
          disabled={!paused && correction.shelved === 0}
          onClick={() => retry.mutate()}
        >
          {paused ? "继续修正" : "重新修正"}
        </Button>
      }
      feedback={
        retry.isError ? (
          <FailureNotice error={retry.error} context="write" />
        ) : retry.isSuccess ? (
          <Notice tone="success">已放回待修正，模型稍后会重新修正这些目录。</Notice>
        ) : null
      }
    />
  );
}
