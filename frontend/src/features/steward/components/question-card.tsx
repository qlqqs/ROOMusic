import { Check } from "lucide-react";
import { StatusTag } from "../../../shared/ui";
import styles from "./question-card.module.css";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

type Option = { label: string; description: string };
export type Question = { question: string; options: Option[]; recommended: number | null; reason: string };

const text = (value: unknown): string => (typeof value === "string" ? value : "");

/** ask_user 的输入（后端已校验，文字仍按不可信文本渲染）；形状不对时不渲染卡片，过程里那一行照常显示。 */
export function questionOf(input: unknown): Question | null {
  if (typeof input !== "object" || input === null) return null;
  const raw = input as Record<string, unknown>;
  const question = text(raw.question);
  const options = Array.isArray(raw.options)
    ? raw.options.flatMap((option): Option[] => {
        if (typeof option !== "object" || option === null) return [];
        const label = text((option as Record<string, unknown>).label);
        return label === "" ? [] : [{ label, description: text((option as Record<string, unknown>).description) }];
      })
    : [];
  if (question === "" || options.length < 2) return null;
  const recommended = typeof raw.recommended === "number" && Number.isInteger(raw.recommended) && raw.recommended >= 0 && raw.recommended < options.length ? raw.recommended : null;
  return { question, options, recommended, reason: text(raw.reason) };
}

type QuestionCardProps = {
  question: Question;
  /** 用户的下一条消息（卡片之后的第一条）；还没回答时是 null。 */
  answer: string | null;
  busy: boolean;
  /** 点选项就把选项文字作为下一条消息发出；没有时（例如后台会话）卡片只读。 */
  onAnswer?: ((text: string) => void) | undefined;
};

/**
 * 管家的选择题（还没回答时贴在输入框正上方，回答之后回到对话里作为只读记录）：选项按管家给的顺序编号 1–4（与模型看到的一致，用户打“2”也对得上；推荐项由提示约定放第一），
 * 编号是键帽样式的小方块；推荐项左侧一道金线、键帽金边，带金色“推荐”标签，推荐理由写在它的说明下面。点一项就作答；也可以直接在输入框中回复。
 * 回答之后卡片只读，与回答文字（选项文字或序号）相同的那一项打勾。
 */
export function QuestionCard({ question, answer, busy, onAnswer }: QuestionCardProps) {
  const m = useMessages(stewardMessages);
  const order = question.options.map((option, index) => ({ option, index }));
  const answered = answer !== null;
  const disabled = answered || busy || onAnswer === undefined;
  return (
    <section className={styles.card} aria-label={m.stewardQuestion}>
      <h3 className={styles.question}>{question.question}</h3>
      <ul className={styles.options}>
        {order.map(({ option, index }) => {
          const recommended = index === question.recommended;
          const chosen = answered && (answer.trim() === option.label.trim() || answer.trim() === String(index + 1));
          return (
            <li key={index}>
              <button type="button" className={styles.option} disabled={disabled} data-chosen={chosen || undefined} data-recommended={recommended || undefined} aria-pressed={answered ? chosen : undefined} onClick={() => onAnswer?.(option.label)}>
                <span className={styles.index} aria-hidden="true">
                  {index + 1}
                </span>
                <span className={styles.labelRow}>
                  <span className={styles.label}>{option.label}</span>
                  {recommended ? <StatusTag tone="accent">{m.recommended}</StatusTag> : null}
                  {chosen ? <Check className={styles.check} size={14} aria-label={m.chosen} /> : null}
                </span>
                {option.description === "" ? null : <span className={styles.description}>{option.description}</span>}
                {recommended && question.reason !== "" ? <span className={styles.reason}>{question.reason}</span> : null}
              </button>
            </li>
          );
        })}
      </ul>
      {answered || onAnswer === undefined ? null : <p className={styles.hint}>{m.replyDirectly}</p>}
    </section>
  );
}
