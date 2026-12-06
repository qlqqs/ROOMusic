import { useEffect, useEffectEvent, useState } from "react";

/** M3U/M3U8 歌单文件：只看扩展名（浏览器给的 MIME 类型各不相同，常常是空的）。 */
export const isPlaylistFile = (file: File) => /\.m3u8?$/i.test(file.name);

const carriesFiles = (event: DragEvent) => event.dataTransfer?.types.includes("Files") === true;

/**
 * 整个窗口都接收拖进来的文件：拖动中返回 true（页面据此显示放下提示），放下时把文件交给 onDrop。
 * 只处理系统文件的拖放（dataTransfer 里有 Files），页面内的拖动排序不受影响。用进出计数判断是否还在窗口里，
 * 经过子元素时的 dragleave 不会让提示闪烁。挂在这一页时，没放准的文件也不会让浏览器离开当前页去打开它。
 */
export function usePlaylistFileDrop(onDrop: (files: File[]) => void): boolean {
  const [over, setOver] = useState(false);
  const drop = useEffectEvent(onDrop);
  useEffect(() => {
    let depth = 0;
    const enter = (event: DragEvent) => {
      if (!carriesFiles(event)) return;
      event.preventDefault();
      depth += 1;
      setOver(true);
    };
    const move = (event: DragEvent) => {
      if (!carriesFiles(event)) return;
      event.preventDefault();
      if (event.dataTransfer !== null) event.dataTransfer.dropEffect = "copy";
    };
    const leave = (event: DragEvent) => {
      if (!carriesFiles(event)) return;
      depth = Math.max(0, depth - 1);
      if (depth === 0) setOver(false);
    };
    const release = (event: DragEvent) => {
      if (!carriesFiles(event)) return;
      event.preventDefault();
      depth = 0;
      setOver(false);
      drop(Array.from(event.dataTransfer?.files ?? []));
    };
    window.addEventListener("dragenter", enter);
    window.addEventListener("dragover", move);
    window.addEventListener("dragleave", leave);
    window.addEventListener("drop", release);
    return () => {
      window.removeEventListener("dragenter", enter);
      window.removeEventListener("dragover", move);
      window.removeEventListener("dragleave", leave);
      window.removeEventListener("drop", release);
    };
  }, []);
  return over;
}
