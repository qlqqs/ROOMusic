import { useQueryClient } from "@tanstack/react-query";
import { Pause, Play } from "lucide-react";
import { useEffect } from "react";
import { useViewerScope, viewerQueryKey } from "../../features/auth";
import { BackgroundQueuesSection, backgroundKeys } from "../../features/background";
import { CurationModelSection, CurationSwitchSection, useCurationSettings, useUpdateCurationSettings } from "../../features/curation";
import { AudioAnalysisSettings, useAudioAnalysisSettings, useSaveAudioAnalysisSettings } from "../../features/library";
import { RecommendationSettings } from "../../features/recommendations";
import { useStewardModels } from "../../features/steward";
import { Button, Page, useMutationToast } from "../../shared/ui";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/**
 * 设置 › 后台处理（管理员）：所有在后台持续运行的工作集中在一页。从上到下：自动整理（总开关、暂停、外部来源）、模型整理（模型修正与模型判断
 * 各自的开关与暂停、整理模型、今日用量）、声音分析（开关、暂停、线程数）、每日推荐（依赖声音分析），最后是所有后台队列的进度表。
 * 页头的“全部暂停 / 全部继续”管自动整理与声音分析两项（模型各层本来就随自动整理一起停）：有在运行的项时是“全部暂停”，否则有暂停的项时是“全部继续”。
 * 任何设置改成功后队列表马上重读，不等下一次轮询。各分组来自各自的功能模块，由这里组合；管理员专用，由路由层的 AdminGate 把关。
 */
export function BackgroundPage() {
  const m = useMessages(routeMessages);
  const queryClient = useQueryClient();
  const { generation, viewer } = useViewerScope();
  const settings = useCurationSettings();
  const models = useStewardModels();
  const mine = settings.data?.enabled_by?.id === viewer.id;
  const effectiveModel = settings.data === undefined ? "" : settings.data.model || (models?.model ?? "");
  const sameReviewModel = mine && models !== undefined && effectiveModel !== "" && models.reviewModel === effectiveModel;

  useEffect(
    () =>
      queryClient.getMutationCache().subscribe((event) => {
        if (event.type === "updated" && event.mutation.state.status === "success") void queryClient.invalidateQueries({ queryKey: backgroundKeys.queues(generation) });
      }),
    [queryClient, generation],
  );

  // 声音分析开关变化后让推荐设置与本人的每日推荐重读：每日推荐能否开启、是否还出现都随之改变。
  const refreshRecommendations = () => {
    void queryClient.invalidateQueries({ queryKey: viewerQueryKey(generation, "recommendations") });
    void queryClient.invalidateQueries({ queryKey: viewerQueryKey(generation, "personal") });
  };

  return (
    <Page title={m.background} description={m.backgroundDescription} actions={<PauseAllButton />}>
      <CurationSwitchSection modelConfigured={models !== undefined && models.model !== ""} />
      <CurationModelSection settings={settings.data} mine={mine} sameReviewModel={sameReviewModel} effectiveModel={effectiveModel} />
      <AudioAnalysisSettings onSonicChanged={refreshRecommendations} />
      <RecommendationSettings />
      <BackgroundQueuesSection />
    </Page>
  );
}

/** 页头的“全部暂停 / 全部继续”：对开着的自动整理与声音分析各发一次请求；都没开时不显示。失败时弹出提示，各分组回到服务器的值。 */
function PauseAllButton() {
  const m = useMessages(routeMessages);
  const curation = useCurationSettings().data;
  const audio = useAudioAnalysisSettings().data;
  const updateCuration = useUpdateCurationSettings();
  const saveAudio = useSaveAudioAnalysisSettings();
  useMutationToast(updateCuration, { failure: { title: m.pauseAllFailed } });
  useMutationToast(saveAudio, { failure: { title: m.pauseAllFailed } });
  const curationOn = curation !== undefined && curation.enabled && curation.inactive_reason === null;
  const sonicOn = audio !== undefined && audio.sonic_status === "enabled";
  const running = (curationOn && !curation.paused) || (sonicOn && !audio.sonic_paused);
  const paused = (curationOn && curation.paused) || (sonicOn && audio.sonic_paused);
  if (!running && !paused) return null;
  const pause = running;
  return (
    <Button
      icon={pause ? <Pause size={16} /> : <Play size={16} />}
      busy={updateCuration.isPending || saveAudio.isPending}
      onClick={() => {
        if (curationOn && curation.paused !== pause) updateCuration.mutate({ paused: pause });
        if (sonicOn && audio.sonic_paused !== pause) saveAudio.mutate({ sonic_paused: pause });
      }}
    >
      {pause ? m.pauseAll : m.resumeAll}
    </Button>
  );
}
