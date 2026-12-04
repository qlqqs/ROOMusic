import type { CitationDTO, ConversationDetailDTO, MessageDTO, RunEndDTO, RunEvent, SearchRecordDTO } from "../api/decoders";
import { messagesFor } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

// 事件 → 回合视图的纯函数。流式显示与刷新后从已落库消息还原用同一种结构，两者显示一致。

/**
 * 模型自带搜索（C8）在过程里的条目名：它不是登记给模型的工具，名字带 $，不会与工具重名。
 * 条目的 input 是 {q: 查询词}，output 是 {results: [{title, url}]}，与 web_search 工具的形状相近，过程条目按同样的规则显示。
 */
export const NATIVE_SEARCH = "$native_web_search";

/** 回答引用的一处来源（C8）：地址与标题，标题可能为空（显示时用域名）。都来自外部网页，只按文字显示。 */
export type Citation = { url: string; title: string };

/** 过程里的一次工具调用。callId 是模型给的调用标识。 */
export type StepItem = {
  callId: string;
  name: string;
  /** 接口工具的中文用途（后端随事件、方案项与落库记录下发）；其余工具没有，名称取 tool-labels。 */
  label?: string;
  /** 这次调用会改动共享或曲库数据（后端随 tool_started 下发）：成功结束后刷新打开的页面。 */
  write?: boolean;
  input: unknown;
  /** awaiting_confirmation：在方案里等用户确认，还没执行（C6）。 */
  status: "running" | "succeeded" | "failed" | "awaiting_confirmation";
  /** 未加来源标记的工具输出；失败时是 {code, message}，没有结果时是 null。 */
  output: unknown;
  errorCode: string | null;
  /** 执行耗时；流式事件里没有，落库后才有。 */
  durationMs: number | null;
  /**
   * 实际执行过：流式里收到的调用都执行过（没执行的不发事件）；落库的以有耗时为准
   * （因上限或取消没有执行的、中断的都没有耗时）。
   */
  executed: boolean;
  /** 回合里排在这次调用之前的文字段数（它所在那一步的文字也算）：方案卡片据此放在这一步的文字之后、后面的回答之前。 */
  textsBefore: number;
};

/** 一步的用量（usage 事件是这一步的最终快照；落库的是助手消息上的计数）；未知的项是 null。 */
/** input 含缓存读取（cached）与缓存创建（cacheWrite）。 */
export type StepUsage = { input: number | null; output: number | null; cached: number | null; cacheWrite: number | null; reasoning: number | null };

/**
 * 一个回合：一条用户消息，加上到下一条用户消息之前的全部助手与工具消息。
 * items 是所有步骤的工具调用（按顺序），texts 是各步的文字（按步骤顺序，可能有空的），usage 是各步的用量。
 * startedAt、endedAt 是用户消息与这一回合最后一条消息的落库时间（实际等待时间）；进行中的部分没有。
 */
export type Turn = {
  key: string;
  userText: string | null;
  items: StepItem[];
  texts: string[];
  citations: Citation[];
  usage: StepUsage[];
  startedAt: string | null;
  endedAt: string | null;
};

/** 运行中插话：还在待并入队列里的一条（按发出顺序）。 */
export type QueuedInput = { id: string; text: string };

/**
 * 并入了的插话：在第 afterStep 步之后成为一条用户消息（messageId），之后的步骤属于以它开头的新回合。
 * itemsBefore、citationsBefore 是并入时已有的条目与来源数，用来把运行切成回合；没收到它的待并入事件（接回时较早的事件省略了）时 text 为 null。
 */
export type AcceptedInput = { id: string; messageId: string; text: string | null; afterStep: number; itemsBefore: number; citationsBefore: number };

/**
 * 一次运行收到的事件归并出的样子；texts 的下标是 step - 1。
 * waiting：在等模型的下一段输出（刚开始，或这一步的工具都执行完了），界面显示“正在想…”。
 * citations：回答引用的来源（C8，各步合在一起、按地址去重）。
 * gap：接回时较早的事件已经省略（C10 的 history_gap），收到的内容不完整，界面改以落库内容为准，结束后再读一次。
 * compactedThrough：这次运行把较早的历史压成了摘要（C10 的 history_compacted），摘要覆盖到的最后一条消息。
 * queued、accepted：运行中插话的待并入队列与已并入的插话。
 * startedAt：服务端的运行开始时间（run_started），用时从这里算起；step：收到的最大步数；usages：按步记下的用量（下标是 step - 1）。
 */
export type RunView = {
  items: StepItem[];
  texts: string[];
  citations: Citation[];
  end: RunEndDTO | null;
  waiting: boolean;
  gap: boolean;
  compactedThrough: string | null;
  queued: QueuedInput[];
  accepted: AcceptedInput[];
  startedAt: string | null;
  step: number;
  usages: (StepUsage | undefined)[];
};

export const emptyRunView: RunView = {
  items: [],
  texts: [],
  citations: [],
  end: null,
  waiting: true,
  gap: false,
  compactedThrough: null,
  queued: [],
  accepted: [],
  startedAt: null,
  step: 0,
  usages: [],
};

/**
 * 按事件序号去重（C10）：断线接回时带着收到的最后一个序号，服务端只回放它之后的内容；序号不大于它的事件已经收到过，丢掉。
 * 回放里合并过的文字序号是合并范围的末尾，服务端按序号给出准确的后缀，这里照常追加。没有序号的事件（旧后端）都收下。
 */
export function isNewEvent(lastSeq: number, event: RunEvent): boolean {
  return event.seq === undefined || event.seq > lastSeq;
}

/** 一次模型自带搜索的条目：搜索事件到达时已经结束，成功或失败；不计耗时。 */
function searchItemOf(search: SearchRecordDTO, textsBefore: number): StepItem {
  const results = (search.results ?? []).map((result) => ({ title: result.title ?? "", url: result.url }));
  const failed = search.status === "failed";
  return {
    callId: search.search_id,
    name: NATIVE_SEARCH,
    input: { q: search.query },
    status: failed ? "failed" : "succeeded",
    output: { results },
    errorCode: failed ? (search.error_code ?? null) : null,
    durationMs: null,
    executed: true,
    textsBefore,
  };
}

/** 合并来源：按地址去重，先出现的在前。 */
export function mergeCitations(current: readonly Citation[], incoming: readonly CitationDTO[]): Citation[] {
  const seen = new Set(current.map((citation) => citation.url));
  const merged = [...current];
  for (const citation of incoming) {
    if (seen.has(citation.url)) continue;
    seen.add(citation.url);
    merged.push({ url: citation.url, title: citation.title ?? "" });
  }
  return merged;
}

/** 归并一个事件；带 step 的事件同时推进当前步数（插话并入后步数继续递增，不回退）。 */
export function applyRunEvent(view: RunView, event: RunEvent): RunView {
  const next = reduceEvent(view, event);
  const step = "step" in event && typeof event.step === "number" ? Math.max(next.step, event.step) : next.step;
  return step === next.step ? next : { ...next, step };
}

function reduceEvent(view: RunView, event: RunEvent): RunView {
  switch (event.type) {
    case "text": {
      const texts = [...view.texts];
      while (texts.length < event.step) texts.push("");
      texts[event.step - 1] = (texts[event.step - 1] ?? "") + event.text;
      return { ...view, texts, waiting: false };
    }
    case "tool_started": {
      const { call_id: callId, name, input, label, write } = event.tool_started;
      const named = { ...(label === undefined ? {} : { label }), ...(write === true ? { write } : {}) };
      // 确认后执行的方案项（C6），或审查批准后执行的项（C7，审查前已经为它发过 tool_started）：已经在列表里，原地换成执行中。
      if (view.items.some((item) => item.callId === callId && (item.status === "awaiting_confirmation" || item.status === "running"))) {
        const items = view.items.map((item) => (item.callId === callId ? { ...item, ...named, input, status: "running" as const, executed: true } : item));
        return { ...view, waiting: false, items };
      }
      return { ...view, waiting: false, items: [...view.items, { callId, name, ...named, input, status: "running", output: null, errorCode: null, durationMs: null, executed: true, textsBefore: event.step ?? view.texts.length }] };
    }
    case "tool_finished": {
      const finished = event.tool_finished;
      const items = view.items.map((item) =>
        item.callId === finished.call_id && (item.status === "running" || item.status === "awaiting_confirmation")
          ? { ...item, status: finished.status, output: finished.output, errorCode: finished.error_code ?? null, executed: item.executed || finished.status === "succeeded" }
          : item,
      );
      return { ...view, items, waiting: !items.some((item) => item.status === "running") };
    }
    case "plan": {
      // 方案里的调用没有执行，作为等待确认的条目放进过程；方案本身由 run-store 交给方案的 store。
      const textsBefore = event.step ?? view.texts.length;
      const known = new Set(view.items.map((item) => item.callId));
      // 后端先为这些调用发过 tool_started：原地改成等待确认、没有执行。
      const items = view.items.map((item) =>
        event.plan.items.some((entry) => entry.call_id === item.callId) ? { ...item, status: "awaiting_confirmation" as const, executed: false } : item,
      );
      for (const entry of event.plan.items) {
        if (known.has(entry.call_id)) continue;
        items.push({ callId: entry.call_id, name: entry.tool, ...(entry.label === undefined ? {} : { label: entry.label }), input: null, status: "awaiting_confirmation", output: null, errorCode: null, durationMs: null, executed: false, textsBefore });
      }
      return { ...view, items, waiting: false };
    }
    case "review_started":
      // 审查由方案或审查的区块显示“审查中”，这里不再显示“正在想…”。
      return { ...view, waiting: false };
    case "review_finished":
      // 审查之后：批准的项接着执行，或模型接着回答。
      return { ...view, waiting: !view.items.some((item) => item.status === "running") };
    case "search": {
      // 同一次搜索再来一次事件时原地替换。
      const item = searchItemOf(event, event.step ?? view.texts.length);
      const known = view.items.some((entry) => entry.callId === item.callId && entry.name === NATIVE_SEARCH);
      return { ...view, waiting: false, items: known ? view.items.map((entry) => (entry.callId === item.callId && entry.name === NATIVE_SEARCH ? item : entry)) : [...view.items, item] };
    }
    case "citations":
      return { ...view, citations: mergeCitations(view.citations, event.citations) };
    case "usage": {
      const { input_tokens, output_tokens, cached_input_tokens, cache_write_tokens, reasoning_tokens } = event.usage;
      const usages = [...view.usages];
      usages[event.step - 1] = {
        input: input_tokens ?? null,
        output: output_tokens ?? null,
        cached: cached_input_tokens ?? null,
        cacheWrite: cache_write_tokens ?? null,
        reasoning: reasoning_tokens ?? null,
      };
      return { ...view, usages };
    }
    case "run_started":
      return { ...view, startedAt: event.started_at };
    case "history_gap":
      return { ...view, gap: true };
    case "history_compacted":
      return { ...view, compactedThrough: event.through_message_id };
    case "input_queued": {
      // 本页发出时已按接口的响应放进队列，事件再来一次时不重复。
      const { id, text } = event.queued;
      if (view.queued.some((entry) => entry.id === id) || view.accepted.some((entry) => entry.id === id)) return view;
      return { ...view, queued: [...view.queued, { id, text }] };
    }
    case "input_withdrawn":
      return { ...view, queued: view.queued.filter((entry) => entry.id !== event.queued_id) };
    case "input_accepted": {
      if (view.accepted.some((entry) => entry.id === event.queued_id)) return view;
      const text = view.queued.find((entry) => entry.id === event.queued_id)?.text ?? null;
      const accepted: AcceptedInput = {
        id: event.queued_id,
        messageId: event.message_id,
        text,
        afterStep: event.step ?? view.texts.length,
        itemsBefore: view.items.length,
        citationsBefore: view.citations.length,
      };
      // 并入之后模型接着回答这条插话。
      return { ...view, queued: view.queued.filter((entry) => entry.id !== event.queued_id), accepted: [...view.accepted, accepted], waiting: true };
    }
    case "input_returned":
      return { ...view, queued: view.queued.filter((entry) => !event.queued_ids.includes(entry.id)) };
    case "done":
      return { ...view, end: event.end, waiting: false };
  }
}

/**
 * 运行里的一段：并入的插话把一次运行切成几个回合。第一段属于发起运行的那句话（继续时并进最后一个回合，key 为 null），
 * 之后每段以一条并入的插话开头，key 是它落库的消息 ID（与刷新后从落库内容还原的回合一致）。
 * 各段的条目按并入时已有的条目数切开，文字按步数切开，条目排在前面的文字段数改为段内的计数。
 */
export type RunSegment = { key: string | null; userText: string | null; items: StepItem[]; texts: string[]; citations: Citation[]; usage: StepUsage[] };

type Cut = { key: string | null; userText: string | null; step: number; items: number; citations: number };

export function runSegmentsOf(view: RunView): { head: RunSegment; rest: RunSegment[] } {
  const start: Cut = { key: null, userText: null, step: 0, items: 0, citations: 0 };
  const cuts = view.accepted.map((entry): Cut => ({ key: entry.messageId, userText: entry.text, step: entry.afterStep, items: entry.itemsBefore, citations: entry.citationsBefore }));
  const segmentOf = (cut: Cut, next: Cut | undefined): RunSegment => {
    const end = next ?? { step: Math.max(view.texts.length, cut.step), items: view.items.length, citations: view.citations.length };
    return {
      key: cut.key,
      userText: cut.userText,
      texts: view.texts.slice(cut.step, end.step),
      items: view.items.slice(cut.items, end.items).map((item) => (cut.step === 0 ? item : { ...item, textsBefore: Math.max(0, item.textsBefore - cut.step) })),
      citations: view.citations.slice(cut.citations, end.citations),
      usage: view.usages.slice(cut.step, next === undefined ? undefined : end.step).filter((entry): entry is StepUsage => entry !== undefined),
    };
  };
  return { head: segmentOf(start, cuts[0]), rest: cuts.map((cut, index) => segmentOf(cut, cuts[index + 1])) };
}

function textOf(message: MessageDTO): string {
  return message.content.map((block) => (block.type === "text" ? block.text : "")).join("");
}

/**
 * 已落库消息 → 回合。助手消息的 content 里 tool_call 块的顺序与 tool_calls 的顺序一致（合同 4.4），按下标对上：
 * 调用标识、名称、参数取自块，状态、输出、错误码与耗时取自存储的调用记录。工具消息的内容已经在调用记录里，不再单独显示。
 * 助手消息上的模型自带搜索（searches）与引用的来源（citations）同样还原成条目与回合的来源，与流式显示一致。
 */
export function turnsFromMessages(messages: readonly MessageDTO[]): Turn[] {
  const turns: Turn[] = [];
  for (const message of messages) {
    if (message.role === "user") {
      turns.push({ key: message.id, userText: textOf(message), items: [], texts: [], citations: [], usage: [], startedAt: message.created_at, endedAt: null });
      continue;
    }
    const current = turns.at(-1);
    if (current !== undefined) current.endedAt = message.created_at;
    if (message.role !== "assistant") continue;
    let turn = current;
    if (turn === undefined) {
      turn = { key: message.id, userText: null, items: [], texts: [], citations: [], usage: [], startedAt: null, endedAt: message.created_at };
      turns.push(turn);
    }
    turn.texts.push(textOf(message));
    turn.usage.push({
      input: message.input_tokens,
      output: message.output_tokens,
      cached: message.cached_input_tokens ?? null,
      cacheWrite: message.cache_write_tokens ?? null,
      reasoning: message.reasoning_tokens ?? null,
    });
    // 模型自带搜索（C8）发生在这一步生成的过程中，排在这一步的工具调用之前；来源合进回合，按地址去重。
    for (const search of message.searches ?? []) turn.items.push(searchItemOf(search, turn.texts.length));
    turn.citations = mergeCitations(turn.citations, message.citations ?? []);
    let index = 0;
    for (const block of message.content) {
      if (block.type !== "tool_call") continue;
      const record = message.tool_calls[index];
      index += 1;
      turn.items.push({
        callId: block.tool_call.id,
        name: block.tool_call.name,
        ...(record?.label === undefined ? {} : { label: record.label }),
        input: block.tool_call.arguments,
        status: record?.status ?? "failed",
        output: record?.output ?? null,
        errorCode: record?.error_code ?? null,
        durationMs: record?.duration_ms ?? null,
        executed: (record?.duration_ms ?? null) !== null,
        textsBefore: turn.texts.length,
      });
    }
  }
  return turns;
}

/** 时间戳的先后：Date.parse 只精确到毫秒，后端的时间到微秒，毫秒相同时再比较小数秒的其余位。 */
export function compareTimestamps(a: string, b: string): number {
  const byMs = Date.parse(a) - Date.parse(b);
  if (byMs !== 0) return byMs;
  const fraction = (value: string) => (/\.(\d+)/.exec(value)?.[1] ?? "").padEnd(9, "0").slice(3, 9);
  return fraction(a).localeCompare(fraction(b));
}

/**
 * 接回一次不是本页发起的运行（刷新页面、另一个标签页、重新打开会话，C10）：已落库的消息里哪些属于这次运行。
 * 这次运行的消息都落在上一次运行结束（last_run_finished_at）之后；接回从头回放，会把它们再显示一遍，所以只取之前的部分。
 * 发消息开始的运行，第一条是用户这次说的话：它留在已落库的部分，回放的内容并进它所在的回合。
 * 返回的是要保留的最后一条消息的序号。
 */
export function runBaseSequenceOf(detail: Pick<ConversationDetailDTO, "messages" | "last_run_finished_at">): number {
  const finished = detail.last_run_finished_at ?? null;
  const first = detail.messages.findIndex((message) => finished === null || compareTimestamps(message.created_at, finished) > 0);
  if (first < 0) return detail.messages.at(-1)?.sequence ?? 0;
  const head = detail.messages[first];
  if (head?.role === "user") return head.sequence;
  return detail.messages[first - 1]?.sequence ?? 0;
}

/**
 * 摘要分界（C10）所在的回合：摘要覆盖到的那条消息属于哪个回合，返回回合的 key（与 turnsFromMessages 一致）；
 * 同一用户回合内也可以生成摘要。尚未读回分界消息时返回 null。
 */
export function compactedTurnKeyOf(messages: readonly MessageDTO[], throughMessageId: string): string | null {
  let key: string | null = null;
  for (const message of messages) {
    if (message.role === "user" || (key === null && message.role === "assistant")) key = message.id;
    if (message.id === throughMessageId) return key;
  }
  return null;
}

/** 上一次运行没有给出最终回答：最后一条消息是用户或工具消息（可以用继续接口接着跑）。 */
export function isIncomplete(messages: readonly MessageDTO[]): boolean {
  const last = messages.at(-1);
  return last !== undefined && last.role !== "assistant";
}

/** 过程摘要的次数：实际执行过的调用。用时另由回合的实际等待时间给出（turnElapsedMs）。 */
export function summarizeSteps(items: readonly StepItem[]): { count: number } {
  return { count: items.filter((item) => item.executed).length };
}

/** 回合的实际等待时间：用户消息到这一回合最后一条消息的落库时间；进行中或缺时间时为 null。 */
export function turnElapsedMs(turn: Pick<Turn, "startedAt" | "endedAt">): number | null {
  if (turn.startedAt === null || turn.endedAt === null) return null;
  return Math.max(0, Date.parse(turn.endedAt) - Date.parse(turn.startedAt));
}

/** 回合用量的合计：各步已知的计数相加（全都未知的项是 null），上下文占用取最后一步的输入。输入与输出都未知时返回 null。 */
export type UsageTotal = { input: number | null; cached: number | null; cacheWrite: number | null; output: number | null; reasoning: number | null; lastInput: number | null };

export function sumUsage(steps: readonly StepUsage[]): UsageTotal | null {
  const total = (key: keyof StepUsage) => {
    const known = steps.map((step) => step[key]).filter((value): value is number => value !== null);
    return known.length === 0 ? null : known.reduce((sum, value) => sum + value, 0);
  };
  const usage = {
    input: total("input"),
    cached: total("cached"),
    cacheWrite: total("cacheWrite"),
    output: total("output"),
    reasoning: total("reasoning"),
    lastInput: steps.at(-1)?.input ?? null,
  };
  return usage.input === null && usage.output === null ? null : usage;
}

/** “用时”的文字：不到 1 秒、N 秒、N 分 M 秒。 */
export function formatElapsed(durationMs: number): string {
  const m = messagesFor(stewardMessages);
  if (durationMs < 1000) return m.underOneSecond;
  const seconds = Math.round(durationMs / 1000);
  if (seconds < 60) return m.seconds(seconds);
  const minutes = Math.floor(seconds / 60);
  const rest = seconds % 60;
  return rest === 0 ? m.minutes(minutes) : m.minutesSeconds(minutes, rest);
}

/**
 * 回合里哪些文字是过程里的话（“我查一下”）：第 i 段之后还有执行过的工具调用时，它是过程里的话，排进过程、收起时不显示；
 * 其余是回答。等确认的方案项（以及已放进方案卡片、审查结果的调用，placedCallIds）与管家的提问（ask_user）不算“之后执行过”，
 * 所以方案前、提问前的那段说明仍是回答。
 * 返回过程里的话的下标。
 */
export function narrationIndexesOf(turn: Pick<Turn, "items" | "texts">, placedCallIds: ReadonlySet<string>): Set<number> {
  let last = 0;
  for (const item of turn.items) {
    if (!item.executed || item.status === "awaiting_confirmation" || item.name === "ask_user" || placedCallIds.has(item.callId)) continue;
    // 模型自带搜索发生在它那一步生成文字之前（textsBefore 已算上那一步的文字），所以只在更早的文字之后。
    last = Math.max(last, item.name === NATIVE_SEARCH ? item.textsBefore - 1 : item.textsBefore);
  }
  const indexes = new Set<number>();
  for (let index = 0; index < Math.min(last, turn.texts.length); index++) {
    if ((turn.texts[index] ?? "").trim() !== "") indexes.add(index);
  }
  return indexes;
}
