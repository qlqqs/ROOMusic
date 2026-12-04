import { MAX_PLAYLIST_NAME } from "./api/decoders";
import { messagesFor } from "../../shared/i18n";
import { personalMessages } from "./messages";

/** 控制字符（C0、DEL 与 C1）：名字里不能有，后端同样拒绝。 */
function isControl(character: string): boolean {
  const code = character.codePointAt(0) ?? 0;
  return code <= 0x1f || (code >= 0x7f && code <= 0x9f);
}

/** 名字规范化：去掉首尾空白，与后端相同。 */
export function normalizePlaylistName(value: string): string {
  return value.trim();
}

/** 名字的问题；没有问题时为 null。长度按 Unicode 码点计算（与后端一致），不是 UTF-16 长度。 */
export function playlistNameProblem(value: string): string | null {
  const m = messagesFor(personalMessages);
  const name = normalizePlaylistName(value);
  if (name === "") return m.nameRequired;
  if ([...name].length > MAX_PLAYLIST_NAME) return m.nameTooLong(MAX_PLAYLIST_NAME);
  if ([...name].some(isControl)) return m.nameInvalid;
  return null;
}

/** “存为歌单”预填的名字：操作者本地的日期，如“队列 2026-11-04”。 */
export function queuePlaylistName(now: Date = new Date()): string {
  const m = messagesFor(personalMessages);
  const pad = (value: number) => String(value).padStart(2, "0");
  return m.queueName(`${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`);
}
