import { AlbumDescription, type ReleaseDetailDTO } from "../../catalog";
import { useReleaseDescription } from "../hooks/use-release-description";

/** 专辑页上管理员看到的版本介绍：catalog 的介绍组件加上保存与“介绍有误”的写入。换版本时由调用方用 key 重新挂载。 */
export function ReleaseDescriptionAdmin({ release }: { release: ReleaseDetailDTO }) {
  const controls = useReleaseDescription({ releaseId: release.id, revision: release.revision });
  return <AlbumDescription description={release.description} controls={controls} />;
}
