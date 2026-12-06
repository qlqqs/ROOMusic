import { useEffect, useEffectEvent, useState } from "react";
import { messagesFor } from "../../../../shared/i18n";
import { governanceMessages } from "../../messages";
import type { CoverTile } from "./cover-picker";

export const LOCAL_KEY = "local:upload";
const MAX_IMAGE_BYTES = 16 * 1024 * 1024;
const IMAGE_TYPES = ["image/jpeg", "image/png", "image/webp"];

/** 本地选的图片：先在浏览器里检查类型、大小并读出尺寸做预览，点“设为封面”才上传；读好后调用 onTaken（选中它）。listenPaste 为 true 时监听粘贴图片。 */
export function useLocalImage(listenPaste: boolean, onReject: (message: string) => void, onTaken: () => void) {
  const [local, setLocal] = useState<{ file: File; tile: CoverTile } | null>(null);
  useEffect(() => {
    const src = local?.tile.src;
    return () => {
      if (src !== undefined) URL.revokeObjectURL(src);
    };
  }, [local]);
  const take = (file: File) => {
    const m = messagesFor(governanceMessages);
    if (!IMAGE_TYPES.includes(file.type)) return onReject(m.coverBadType);
    if (file.size > MAX_IMAGE_BYTES) return onReject(m.coverTooLarge);
    const src = URL.createObjectURL(file);
    const image = new Image();
    image.onload = () => {
      setLocal({ file, tile: { key: LOCAL_KEY, name: file.name, dir: "", dirLabel: "", width: image.naturalWidth, height: image.naturalHeight, src, local: true } });
      onTaken();
    };
    image.onerror = () => {
      URL.revokeObjectURL(src);
      onReject(m.coverBadType);
    };
    image.src = src;
  };
  const onPaste = useEffectEvent((event: ClipboardEvent) => {
    const file = [...(event.clipboardData?.files ?? [])].find((item) => item.type.startsWith("image/"));
    if (file !== undefined) take(file);
  });
  useEffect(() => {
    if (!listenPaste) return;
    const listener = (event: ClipboardEvent) => onPaste(event);
    document.addEventListener("paste", listener);
    return () => document.removeEventListener("paste", listener);
  }, [listenPaste]);
  return { local, take };
}
