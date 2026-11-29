import { Link } from "@tanstack/react-router";
import { Globe, PenLine, Scale, Wand } from "lucide-react";
import { useState } from "react";
import { formatCount } from "../../../shared/lib/number";
import { Button, ConfirmDialog, FailureNotice, Notice, ProcessAction, ProcessRow } from "../../../shared/ui";
import type { CorrectionProgressDTO, CurationProgressDTO } from "../api/decoders";
import { useCurationProgress, useCurationSettings } from "../hooks/use-curation";
import { useRetryCorrections } from "../hooks/use-corrections";
import { useRetryCuration } from "../hooks/use-match-decisions";
import { modelBlock, redoLock, useRedoCorrectionsAction, useRedoJudgementsAction, useRequeryAllAction } from "./redo-actions";

/**
 * “全库处理”表里自动整理的三行，接在程序扫描后面，按整理链的实际顺序：模型修正、外部查询、模型判断。
 * 每行的操作是做法下拉加“开始”：默认只处理搁置或没定的（重新修正、重新查询、重新判断），可选全部重做（先确认，确认框只写数量）。
 * 作用写在“开始”的悬停提示里；选中的做法没事可做时“开始”停用（悬停仍有说明）。没配模型或模型层暂停时，模型的全部重做停用并写明原因；
 * 全库重扫进行中时三个全部重做都停用。现状一栏只写有内容的数目。
 * 单张专辑的重新查询与逐项的重试留在各自的位置。从未打开过自动整理时收成一行，链到“自动整理”标签。
 */
export function CurationProcessRows() {
  const settings = useCurationSettings();
  const progress = useCurationProgress(settings.data);
  const neverEnabled = settings.data !== undefined && !settings.data.enabled && settings.data.enabled_at === null;
  if (neverEnabled) {
    return (
      <ProcessRow
        icon={<Wand size={16} />}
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
    const retry = progress.isError ? <Button variant="outline" onClick={() => void progress.refetch()}>重试</Button> : undefined;
    return (
      <>
        <ProcessRow icon={<PenLine size={16} />} name="模型修正" status={status} action={retry} />
        <ProcessRow icon={<Globe size={16} />} name="外部查询" status={status} />
        <ProcessRow icon={<Scale size={16} />} name="模型判断" status={status} />
      </>
    );
  }
  const lock = redoLock(data);
  const model = modelBlock(data.model);
  return (
    <>
      <CorrectionRow correction={data.correction} block={lock ?? model} />
      <QueryRow releases={data.releases} block={lock} />
      <JudgementRow shelved={data.model.items.shelved} block={lock ?? model} />
    </>
  );
}

/** 外部查询：未匹配与有冲突的数目（有冲突链到外部匹配）；没有可重查的时“重新查询”停用，确认框写明范围（与后端 recheckEligibleSQL 一致）。 */
function QueryRow({ releases, block }: { releases: CurationProgressDTO["releases"]; block: string | null }) {
  const [open, setOpen] = useState(false);
  const retry = useRetryCuration();
  const all = useRequeryAllAction(block, retry.reset);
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
      icon={<Globe size={16} />}
      name="外部查询"
      status={status}
      action={
        <ProcessAction
          label="外部查询的做法"
          options={[
            { value: "unsettled", label: "重新查询", tooltip: "重新向外部资料库查询没匹配上、有冲突和搁置的专辑；已经确定匹配的不动", disabled: count === 0 },
            all.option,
          ]}
          onStart={(value) => {
            if (value === all.option.value) all.open();
            else {
              retry.reset();
              setOpen(true);
            }
          }}
        />
      }
      feedback={retry.isSuccess && !open ? <Notice tone="success">已排上重新查询 {formatCount(retry.data.data.count)} 张，结果由后台写回。</Notice> : all.feedback}
    >
      {all.dialog}
      <ConfirmDialog
        open={open}
        title="重新查询？"
        confirmLabel="重新查询"
        pending={retry.isPending}
        error={retry.isError ? <FailureNotice error={retry.error} context="write" /> : undefined}
        onCancel={() => setOpen(false)}
        onConfirm={() => {
          all.reset();
          retry.mutate("releases", { onSuccess: () => setOpen(false) });
        }}
      >
        <p>将重新查询 {formatCount(count)} 张专辑：没匹配上、有冲突和搁置的，以及只认到专辑组或版本拿不准的。确定认到版本的不动。</p>
      </ConfirmDialog>
    </ProcessRow>
  );
}

/** 模型判断：搁置项（模型多次没给出可用结论）的数目；没有搁置时“重新判断”停用。逐项的重试在“自动整理 › 模型判断”的搁置项列表里。 */
function JudgementRow({ shelved, block }: { shelved: number; block: string | null }) {
  const retry = useRetryCuration();
  const all = useRedoJudgementsAction(block, retry.reset);
  return (
    <ProcessRow
      icon={<Scale size={16} />}
      name="模型判断"
      status={shelved === 0 ? null : `搁置 ${formatCount(shelved)} 项`}
      action={
        <ProcessAction
          label="模型判断的做法"
          options={[{ value: "shelved", label: "重新判断", tooltip: "模型试了几次都没下结论的项（搁置项）放回去，让模型再判断一次", disabled: shelved === 0 }, all.option]}
          busy={retry.isPending}
          busyText="正在放回"
          onStart={(value) => {
            if (value === all.option.value) all.open();
            else {
              all.reset();
              retry.mutate("shelved");
            }
          }}
        />
      }
      feedback={
        retry.isError ? (
          <FailureNotice error={retry.error} context="write" />
        ) : retry.isSuccess ? (
          <Notice tone="success">已放回 {formatCount(retry.data.data.count)} 项，模型稍后重新判断。</Notice>
        ) : (
          all.feedback
        )
      }
    >
      {all.dialog}
    </ProcessRow>
  );
}

/** 模型修正：搁置的目录（模型三次都没给出可用结果）；拒绝率过高而暂停时写明原因，按钮是“继续修正”。两者是同一个请求，没事可做时按钮停用。 */
function CorrectionRow({ correction, block }: { correction: CorrectionProgressDTO; block: string | null }) {
  const retry = useRetryCorrections();
  const all = useRedoCorrectionsAction(block, retry.reset);
  const paused = correction.pause_reason !== null;
  const share = correction.rejection_rate === null ? "" : `（${Math.round(correction.rejection_rate * 100)}%）`;
  const parts = [correction.shelved === 0 ? null : `搁置 ${formatCount(correction.shelved)} 个目录`, correction.redo_waiting === 0 ? null : `待重新修正 ${formatCount(correction.redo_waiting)} 个`].filter((part) => part !== null);
  const status = paused ? `已暂停：核对时被拒的比例过高${share}` : parts.length === 0 ? null : parts.join(" · ");
  return (
    <ProcessRow
      icon={<PenLine size={16} />}
      name="模型修正"
      status={status}
      action={
        <ProcessAction
          label="模型修正的做法"
          options={[
            {
              value: "shelved",
              label: paused ? "继续修正" : "重新修正",
              tooltip: paused ? "模型的修正被核对拒掉太多，已自动暂停；换好整理模型后选这项继续" : "模型三次都没修正成功的目录（搁置）放回去，让模型再修正一次",
              disabled: !paused && correction.shelved === 0,
            },
            all.option,
          ]}
          busy={retry.isPending}
          busyText="正在放回"
          onStart={(value) => {
            if (value === all.option.value) all.open();
            else {
              all.reset();
              retry.mutate();
            }
          }}
        />
      }
      feedback={
        retry.isError ? (
          <FailureNotice error={retry.error} context="write" />
        ) : retry.isSuccess ? (
          <Notice tone="success">已放回待修正，模型稍后会重新修正这些目录。</Notice>
        ) : (
          all.feedback
        )
      }
    >
      {all.dialog}
    </ProcessRow>
  );
}
