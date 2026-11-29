import { ArtistCandidatesView, useArtistCommands, type ArtistCandidateKind, type ArtistCandidateStatus } from "../../features/governance";
import { Page } from "../../shared/ui";
import { useArtistDataRefresh } from "./use-artist-refresh";

/** “重复艺人”（管理员，路由层 AdminGate 把关）：合并或忽略之后刷新艺人、目录、搜索与收藏。page、status 与 kind 来自地址。 */
export function ArtistCandidatesPage({ page, status, kind }: { page: number; status: ArtistCandidateStatus; kind: ArtistCandidateKind }) {
  const refresh = useArtistDataRefresh();
  const commands = useArtistCommands({ refresh });
  return (
    <Page title="重复艺人">
      <ArtistCandidatesView page={page} status={status} kind={kind} commands={commands} />
    </Page>
  );
}
