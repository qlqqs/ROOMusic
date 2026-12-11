import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import type { AudioAnalysisSettingsPatch } from "../api/decoders";
import { fetchAudioAnalysisSettings, saveAudioAnalysisSettings } from "../api/endpoints";
import { libraryKeys } from "../query-keys";

/** 音频分析的管理员设置（声音分析开关、暂停、同时分析首数）。 */
export function useAudioAnalysisSettings() {
  const { generation } = useViewerScope();
  return useQuery({ queryKey: libraryKeys.analysisSettings(generation), queryFn: ({ signal }) => fetchAudioAnalysisSettings(signal), select: (response) => response.data });
}

/**
 * 改音频分析设置：响应写回缓存，并重读分析进度（相似曲目、自动续播的入口随之出现或隐藏）。
 * 声音分析开关变化时调用 onSonicChanged，由页面让依赖它的推荐设置重读。连续修改按顺序发送。
 */
export function useSaveAudioAnalysisSettings(onSonicChanged?: () => void) {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  return useMutation({
    scope: { id: "audio-analysis-settings" },
    mutationFn: (patch: AudioAnalysisSettingsPatch) => saveAudioAnalysisSettings(patch),
    onSuccess: async (response, patch) => {
      if (!scope.isCurrent()) return;
      const key = libraryKeys.analysisSettings(scope.generation);
      await queryClient.cancelQueries({ queryKey: key });
      queryClient.setQueryData(key, response);
      void queryClient.invalidateQueries({ queryKey: libraryKeys.analysisProgress(scope.generation) });
      if (patch.sonic_enabled !== undefined) onSonicChanged?.();
    },
  });
}
