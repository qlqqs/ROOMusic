import { useNavigate } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import { useState } from "react";
import { CreatePlaylistDialog } from "../../features/personal";
import { Button } from "../../shared/ui";
import { useMessages } from "../../shared/i18n";
import { shellMessages } from "./messages";

/** “新建歌单”（＋）：侧栏“我的歌单”一行与“我的”页共用歌单页的新建对话框，建好后打开这个歌单。 */
export function NewPlaylistButton() {
  const m = useMessages(shellMessages);
  const navigate = useNavigate();
  const [creating, setCreating] = useState(false);
  return (
    <>
      <Button variant="icon" icon={<Plus size={16} />} label={m.newPlaylist} onClick={() => setCreating(true)} />
      <CreatePlaylistDialog
        open={creating}
        title={m.newPlaylist}
        submitLabel={m.create}
        onClose={() => setCreating(false)}
        onCreated={(result) => {
          setCreating(false);
          void navigate({ to: "/me/playlists/$playlistId", params: { playlistId: result.playlist.id } });
        }}
      />
    </>
  );
}
