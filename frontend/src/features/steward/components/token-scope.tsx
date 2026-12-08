import { Eye, PencilLine, Upload } from "lucide-react";
import type { TokenScope } from "../api/decoders";

const icons = { read: Eye, read_write: PencilLine, upload: Upload } as const;

/** 令牌权限的图标：新建对话框的选项卡片与列表的权限标签用同一组，读屏名由旁边的文字给出。 */
export function ScopeIcon({ scope, size = 16 }: { scope: TokenScope; size?: number }) {
  const Icon = icons[scope];
  return <Icon size={size} aria-hidden="true" />;
}
