// 上传前的文件整理：从拖放或选择得到带相对路径的文件，按扩展名筛选，再按顶层文件夹分组。纯函数与浏览器文件接口，不发请求。

/** 扫描器读取的音频格式与候选格式的并集（backend/internal/library/scan_filter.go）。 */
const audioExtensions = new Set([".flac", ".mp3", ".ogg", ".opus", ".wav", ".m4a", ".ape", ".wv", ".aif", ".aiff", ".dsf", ".dff", ".aac", ".mka", ".wma", ".tak"]);
/** 随专辑一起上传的附件：封面与小册子（attachments.go）、歌词、CUE 与抓轨日志。 */
const companionExtensions = new Set([".pdf", ".jpg", ".jpeg", ".png", ".gif", ".bmp", ".tif", ".tiff", ".webp", ".lrc", ".cue", ".log"]);
/** 扫描器内置忽略的文件夹（scan_filter.go）：里面的文件不上传。 */
const ignoredDirectories = new Set(["@eadir", "#recycle", "@recycle", "@recently-snapshot", "#snapshot", "$recycle.bin", "system volume information", "lost+found", "__macosx", "@appmeta", "@team"]);

/** 拖放或选择得到的一个文件；relativePath 用 “/” 分隔，没有文件夹的零散文件只有文件名。 */
export type PickedFile = { file: File; relativePath: string };

export type UploadFileEntry = {
  /** 相对所选音乐目录的路径：文件夹组以文件夹名开头，零散文件只有文件名。 */
  path: string;
  file: File;
  audio: boolean;
};

export type UploadGroup = {
  /** 音乐目录顶层的文件夹名；零散文件组为 null，文件直接放在目录顶层。 */
  name: string | null;
  files: UploadFileEntry[];
};

export type GroupedSelection = { groups: UploadGroup[]; skipped: string[] };

function extensionOf(name: string): string {
  const dot = name.lastIndexOf(".");
  return dot <= 0 ? "" : name.slice(dot).toLowerCase();
}

export function isAudioName(name: string): boolean {
  return audioExtensions.has(extensionOf(name));
}

/** 能上传的文件：每一段都不以点开头、不在忽略的文件夹里，扩展名是音频或附件。 */
function accepted(segments: readonly string[]): boolean {
  if (segments.some((segment) => segment === "" || segment.startsWith("."))) return false;
  if (segments.slice(0, -1).some((segment) => ignoredDirectories.has(segment.toLowerCase()))) return false;
  const extension = extensionOf(segments[segments.length - 1] ?? "");
  return audioExtensions.has(extension) || companionExtensions.has(extension);
}

/**
 * 把新选的文件并进已有分组：拖入或选择的顶层文件夹各成一组，零散文件合成一组（name 为 null），同名的组合并；
 * 同一路径再次选入时以新的为准。不支持的文件不进分组，返回它们的相对路径。
 */
export function groupFiles(existing: readonly UploadGroup[], picked: readonly PickedFile[]): GroupedSelection {
  const groups = new Map<string | null, UploadGroup>(existing.map((group) => [group.name, { ...group, files: [...group.files] }]));
  const skipped: string[] = [];
  for (const { file, relativePath } of picked) {
    const segments = relativePath.split("/").filter((segment) => segment !== "");
    if (segments.length === 0 || !accepted(segments)) {
      skipped.push(relativePath || file.name);
      continue;
    }
    const name = segments.length === 1 ? null : (segments[0] as string);
    const path = segments.join("/");
    const group = groups.get(name) ?? { name, files: [] };
    const entry: UploadFileEntry = { path, file, audio: isAudioName(path) };
    const index = group.files.findIndex((other) => other.path === path);
    if (index === -1) group.files.push(entry);
    else group.files[index] = entry;
    groups.set(name, group);
  }
  return { groups: [...groups.values()], skipped };
}

export function groupTrackCount(group: UploadGroup): number {
  return group.files.filter((entry) => entry.audio).length;
}

export function groupBytes(group: UploadGroup): number {
  return group.files.reduce((sum, entry) => sum + entry.file.size, 0);
}

/** 文件选择框：选文件夹时浏览器给出 webkitRelativePath（含顶层文件夹），选文件时为空。 */
export function pickedFromInput(files: FileList | readonly File[]): PickedFile[] {
  return Array.from(files, (file) => ({ file, relativePath: file.webkitRelativePath || file.name }));
}

function readEntries(reader: FileSystemDirectoryReader): Promise<FileSystemEntry[]> {
  return new Promise((resolve, reject) => reader.readEntries(resolve, reject));
}

function fileOf(entry: FileSystemFileEntry): Promise<File> {
  return new Promise((resolve, reject) => entry.file(resolve, reject));
}

async function walk(entry: FileSystemEntry, out: PickedFile[]): Promise<void> {
  if (entry.isFile) {
    out.push({ file: await fileOf(entry as FileSystemFileEntry), relativePath: entry.fullPath.replace(/^\/+/, "") });
    return;
  }
  if (!entry.isDirectory) return;
  const reader = (entry as FileSystemDirectoryEntry).createReader();
  // readEntries 每次只给一批，读到空为止。
  for (;;) {
    const batch = await readEntries(reader);
    if (batch.length === 0) return;
    for (const child of batch) await walk(child, out);
  }
}

/** 拖放：文件夹递归展开，路径取拖入时的顶层名字起算。浏览器不给目录入口时退回只取文件。 */
export async function pickedFromDataTransfer(transfer: DataTransfer): Promise<PickedFile[]> {
  const entries = Array.from(transfer.items, (item) => (item.kind === "file" ? item.webkitGetAsEntry() : null));
  if (entries.every((entry) => entry === null)) return pickedFromInput(transfer.files);
  const out: PickedFile[] = [];
  for (const entry of entries) if (entry !== null) await walk(entry, out);
  return out;
}
