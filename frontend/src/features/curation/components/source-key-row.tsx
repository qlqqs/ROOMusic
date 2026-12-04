import { type ReactNode, useState } from "react";
import { SecretField, SettingRow } from "../../../shared/ui";
import type { CurationSourceDTO } from "../api/decoders";
import styles from "./curation-sections.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

type SourceKey = NonNullable<CurationSourceDTO["keys"]>[number];

/** 各源各把密钥的名称与获取方式（键是“源.密钥名”）；没登记的密钥按标识原样显示，没有链接。 */
// alwaysOptional：这把密钥本来就可以不填（标签里已写明），不再另加“不填也能用”。
const keyGuides: Record<string, { label: string; url: string; linkText: string; alwaysOptional?: true; how: (link: ReactNode) => ReactNode }> = {
  "acoustid.application": {
    get label() { return messagesFor(curationMessages).keyAcoustidApp; },
    url: "https://acoustid.org/new-application",
    get linkText() { return messagesFor(curationMessages).linkRegisterApp; },
    how: (link) => <>{messagesFor(curationMessages).howAcoustidAppBefore}{link}{messagesFor(curationMessages).howAcoustidAppAfter}</>,
  },
  "acoustid.user": {
    get label() { return messagesFor(curationMessages).keyAcoustidUser; },
    url: "https://acoustid.org/api-key",
    get linkText() { return messagesFor(curationMessages).linkThisPage; },
    how: (link) => <>{messagesFor(curationMessages).howAcoustidUserBefore}{link}{messagesFor(curationMessages).howAcoustidUserAfter}</>,
  },
  "fanarttv.project": {
    get label() { return messagesFor(curationMessages).keyFanartProject; },
    url: "https://fanart.tv/get-an-api-key/",
    get linkText() { return messagesFor(curationMessages).linkApplyPage; },
    how: (link) => <>{messagesFor(curationMessages).howFanartProjectBefore}{link}{messagesFor(curationMessages).howFanartProjectAfter}</>,
  },
  "fanarttv.personal": {
    get label() { return messagesFor(curationMessages).keyFanartPersonal; },
    url: "https://fanart.tv/get-an-api-key/",
    get linkText() { return messagesFor(curationMessages).linkThisPage; },
    alwaysOptional: true,
    how: (link) => <>{messagesFor(curationMessages).howFanartPersonalBefore}{link}{messagesFor(curationMessages).howFanartPersonalAfter}</>,
  },
  "theaudiodb.api_key": {
    get label() { return messagesFor(curationMessages).keyAudioDb; },
    url: "https://www.theaudiodb.com/free_music_api",
    get linkText() { return messagesFor(curationMessages).linkThisPage; },
    how: (link) => <>{messagesFor(curationMessages).howAudioDbBefore}{link}{messagesFor(curationMessages).howAudioDbAfter}</>,
  },
};

/** 密钥的说明：无效时先说无效；去哪里申请只在没填或无效时写（填好了就不用再看）。什么都不用写时是 null。 */
function keyDescription(source: CurationSourceDTO, sourceKey: SourceKey): ReactNode {
  const m = messagesFor(curationMessages);
  const guide = keyGuides[`${source.id}.${sourceKey.name}`];
  const invalid = sourceKey.status === "invalid";
  // 可选的密钥说明不填也能用；Fanart.tv 的项目密钥可选是因为发布版内置了一把。标签里已写“可选”的不再重复。
  const optional =
    sourceKey.optional === true && !sourceKey.configured && guide?.alwaysOptional !== true
      ? source.id === "fanarttv" && sourceKey.name === "project"
        ? m.keyBundled
        : m.keyOptional
      : null;
  const how =
    guide === undefined || (sourceKey.configured && !invalid) ? null : (
      guide.how(
        <a href={guide.url} target="_blank" rel="noreferrer">
          {guide.linkText}
        </a>,
      )
    );
  if (!invalid && optional === null && how === null) return null;
  return (
    <>
      {invalid ? <span className={styles.reason}>{m.keyRejected(source.name)}</span> : null}
      {optional}
      {how}
    </>
  );
}

/** 一把密钥的名称（如 AcoustID 的用户密钥、Fanart.tv 的项目密钥）。 */
export function keyLabel(sourceId: string, name: string): string {
  return keyGuides[`${sourceId}.${name}`]?.label ?? name;
}

/**
 * 需要密钥的源（AcoustID、Fanart.tv、TheAudioDB）在开关之下、每把密钥一行从属行，控件是密钥框（SecretField）：
 * 没填时直接是输入框（占位“未填写”），输入后 ✓ 或 Enter 保存；已填显示掩码与末四位，点框就地更换（✓ 保存、✕ 或 Esc 取消），
 * 框内的清除图标清除密钥（不另确认）。无效的密钥框线标红。保存与清除由调用方的 mutation 完成，结果写回源的列表。
 */
export function SourceKeyRow({
  source,
  sourceKey,
  busy,
  onSave,
}: {
  source: CurationSourceDTO;
  sourceKey: SourceKey;
  busy: boolean;
  onSave: (key: string | null, done: () => void) => void;
}) {
  const m = useMessages(curationMessages);
  const [draft, setDraft] = useState("");
  const [editing, setEditing] = useState(false);
  const label = keyLabel(source.id, sourceKey.name);
  const finish = () => {
    setDraft("");
    setEditing(false);
  };
  const saved = sourceKey.configured ? sourceKey.last_four : null;
  const showSaved = saved !== null && !editing;
  const description = keyDescription(source, sourceKey);

  return (
    <SettingRow label={label} description={description ?? undefined} nested stacked plainLabel={showSaved}>
      {({ controlId, descriptionId }) => (
        <SecretField
          fill
          name={m.keyOf(source.name, label)}
          id={controlId}
          describedBy={descriptionId}
          saved={saved}
          editing={editing}
          onEdit={() => setEditing(true)}
          onCancel={saved === null ? undefined : finish}
          value={draft}
          onChange={setDraft}
          onSave={() => {
            const key = draft.trim();
            if (key !== "") onSave(key, finish);
          }}
          onClear={showSaved ? () => onSave(null, finish) : undefined}
          placeholder={saved === null ? m.notFilled : m.newKey(label)}
          invalid={sourceKey.status === "invalid"}
          busy={busy}
          clearing={busy}
        />
      )}
    </SettingRow>
  );
}
