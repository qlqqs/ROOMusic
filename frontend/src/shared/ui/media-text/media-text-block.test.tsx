import { act, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { artistBio } from "../../../test/artist-media-data";
import { deferred } from "../../../test/deferred";
import { applyLocale } from "../../i18n";
import { MediaTextBlock, type MediaTextAdmin, type MediaTextDTO, type MediaTextLabels } from "./media-text-block";
import styles from "./media-text-block.module.css";

const english: MediaTextDTO = { ...artistBio, lang: "en", text: "A synthetic biography." };
const labels: MediaTextLabels = {
  region: "艺人简介",
  editRegion: "编辑艺人简介",
  field: "简介",
  sourceDialog: "简介来源",
  sourceSummary: (parts) => `简介来源：${parts}`,
  add: "添加简介",
  edit: "编辑简介",
  wrong: "简介有误",
  expand: "展开",
  collapse: "收起",
  save: "保存",
  saving: "正在保存",
  cancel: "取消",
};

function setup(media: MediaTextDTO | null = artistBio) {
  const user = userEvent.setup();
  const admin = {
    load: vi.fn<MediaTextAdmin["load"]>().mockResolvedValue(null),
    save: vi.fn<MediaTextAdmin["save"]>().mockResolvedValue(true),
    reject: vi.fn<MediaTextAdmin["reject"]>(),
    hidden: false,
  };
  function Fixture() {
    const [saving, setSaving] = useState(false);
    const save: MediaTextAdmin["save"] = async (text, lang) => {
      setSaving(true);
      try {
        return await admin.save(text, lang);
      } finally {
        setSaving(false);
      }
    };
    return <MediaTextBlock media={media} admin={{ ...admin, save, saving }} labels={labels} />;
  }
  render(<Fixture />);
  const open = () => user.click(screen.getByRole("button", { name: media === null ? labels.add : labels.edit }));
  return { user, admin, open };
}

const field = () => screen.getByRole<HTMLTextAreaElement>("textbox", { name: labels.field });
const radio = (name: string | RegExp) => screen.getByRole<HTMLInputElement>("radio", { name });
const saveButton = () => screen.getByRole("button", { name: labels.save });

afterEach(() => applyLocale("zh-CN", "zh-CN"));

it("默认选正在显示的语言，并在打开时预读另一种语言", async () => {
  const { admin, open } = setup(english);
  await open();
  const languages = within(screen.getByRole("radiogroup", { name: "语言" }));
  expect(languages.getAllByRole("radio")).toHaveLength(2);
  expect(languages.getByRole<HTMLInputElement>("radio", { name: "English" }).checked).toBe(true);
  expect(languages.getByRole<HTMLInputElement>("radio", { name: "中文" }).checked).toBe(false);
  expect(field().value).toBe(english.text);
  expect(admin.load).toHaveBeenCalledExactlyOnceWith("zh");
});

it.each([
  { locale: "zh-CN", group: "语言", name: "中文", other: "en" },
  { locale: "en", group: "Language", name: "English", other: "zh" },
] as const)("没有内容时按界面语言 $locale 打开空白编辑框", async ({ locale, group, name, other }) => {
  applyLocale(locale, locale);
  const { admin, open } = setup(null);
  await open();
  expect(within(screen.getByRole("radiogroup", { name: group })).getByRole<HTMLInputElement>("radio", { name }).checked).toBe(true);
  expect(field().value).toBe("");
  expect(admin.load).toHaveBeenCalledExactlyOnceWith(other);
});

it.each([english.text, null])("切换后等待读取，并用返回的正文预填（%s）", async (value) => {
  const { user, admin, open } = setup();
  let finishRead = (_value: string | null) => {};
  const reading = new Promise<string | null>((resolve) => { finishRead = resolve; });
  admin.load.mockReturnValue(reading);
  await open();
  expect(admin.load).toHaveBeenCalledExactlyOnceWith("en");
  await user.click(radio("English"));
  expect(radio("English").checked).toBe(true);
  expect(field().readOnly).toBe(true);
  expect(field().getAttribute("aria-busy")).toBe("true");
  expect(screen.getByPlaceholderText("正在读取…")).toBe(field());
  await user.type(field(), "不能在读取时输入");
  expect(field().value).toBe("");

  await act(async () => finishRead(value));
  expect(field().value).toBe(value ?? "");
  expect(field().readOnly).toBe(false);
  expect(field().hasAttribute("aria-busy")).toBe(false);
  expect(screen.queryByPlaceholderText("正在读取…")).toBeNull();
});

it("分别保留草稿，标出另一种语言的未保存修改，逐份保存并在最后关闭", async () => {
  const { user, admin, open } = setup();
  admin.load.mockResolvedValue(english.text);
  await open();
  await user.clear(field());
  await user.type(field(), "  中文草稿  ");
  await user.click(radio("English"));
  expect(field().value).toBe(english.text);
  const chineseDraft = radio("中文（有未保存的修改）");
  const marker = chineseDraft.labels?.[0]?.querySelector(`.${styles.unsaved}`);
  expect(marker?.getAttribute("aria-hidden")).toBe("true");
  await user.clear(field());
  await user.type(field(), "  English draft 与中文  ");

  await user.click(chineseDraft);
  expect(field().value).toBe("  中文草稿  ");
  await user.click(radio("English（有未保存的修改）"));
  expect(field().value).toBe("  English draft 与中文  ");
  await user.click(saveButton());
  expect(admin.save).toHaveBeenCalledExactlyOnceWith("English draft 与中文", "en");
  expect(radio("中文").checked).toBe(true);
  expect(radio("English").checked).toBe(false);
  expect(field().value).toBe("  中文草稿  ");
  expect(document.activeElement).toBe(field());

  await user.click(saveButton());
  expect(admin.save).toHaveBeenNthCalledWith(2, "中文草稿", "zh");
  expect(screen.queryByRole("region", { name: labels.editRegion })).toBeNull();
});

it("保存请求返回前锁定语言和正文，成功且另一种语言没有草稿时关闭", async () => {
  const { user, admin, open } = setup();
  const pending = deferred<boolean>();
  admin.save.mockReturnValueOnce(pending.promise);
  await open();
  await user.clear(field());
  await user.type(field(), "中文待保存草稿");
  await user.click(saveButton());
  expect(admin.save).toHaveBeenCalledExactlyOnceWith("中文待保存草稿", "zh");

  expect(radio("中文").disabled).toBe(true);
  expect(radio("English").disabled).toBe(true);
  expect(field().readOnly).toBe(true);
  await user.click(radio("English"));
  expect(radio("中文").checked).toBe(true);
  await user.type(field(), "不能在保存时输入");
  expect(field().value).toBe("中文待保存草稿");

  await act(async () => pending.resolve(true));
  expect(screen.queryByRole("region", { name: labels.editRegion })).toBeNull();
});

it("保存成功后切到另一种语言的草稿并聚焦，清除已保存语言的未保存标记", async () => {
  applyLocale("en", "en");
  const { user, admin, open } = setup();
  const pending = deferred<boolean>();
  admin.save.mockReturnValueOnce(pending.promise);
  await open();
  await user.click(radio("English"));
  await user.type(field(), "An unsaved English draft");
  await user.click(radio("中文"));
  const englishDraft = radio(/^English ?\(unsaved changes\)$/);
  expect(englishDraft.labels?.[0]?.textContent).toBe("English (unsaved changes)");
  await user.clear(field());
  await user.type(field(), "要保存的中文草稿");
  await user.click(saveButton());
  expect(admin.save).toHaveBeenCalledExactlyOnceWith("要保存的中文草稿", "zh");
  expect(radio("中文").checked).toBe(true);

  await act(async () => pending.resolve(true));
  expect(radio("English").checked).toBe(true);
  const saved = radio("中文");
  expect(saved.labels?.[0]?.querySelector(`.${styles.unsaved}`)).toBeNull();
  expect(field().value).toBe("An unsaved English draft");
  expect(document.activeElement).toBe(field());
});

it("保存返回 false 时保留草稿，恢复语言切换和正文编辑", async () => {
  const { user, admin, open } = setup();
  const pending = deferred<boolean>();
  admin.save.mockReturnValueOnce(pending.promise);
  await open();
  await user.clear(field());
  await user.type(field(), "这份草稿应保留");
  await user.click(saveButton());
  expect(field().readOnly).toBe(true);

  await act(async () => pending.resolve(false));
  expect(screen.getByRole("region", { name: labels.editRegion })).toBeTruthy();
  expect(radio("中文").checked).toBe(true);
  expect(radio("中文").disabled).toBe(false);
  expect(radio("English").disabled).toBe(false);
  expect(field().readOnly).toBe(false);
  expect(field().value).toBe("这份草稿应保留");
  await user.type(field(), "。");
  expect(field().value).toBe("这份草稿应保留。");
});

it.each([
  { media: artistBio, from: "中文", to: "English", error: "无法读取英文内容，请重试。" },
  { media: english, from: "English", to: "中文", error: "无法读取中文内容，请重试。" },
])("切换到 $to 读取失败后退回原语言，重试成功后恢复编辑", async ({ media, from, to, error }) => {
  const { user, admin, open } = setup(media);
  admin.load.mockRejectedValue(new Error("读取失败"));
  await open();
  expect(screen.queryByRole("alert")).toBeNull();
  await user.click(radio(to));
  expect((await screen.findByRole("alert")).textContent).toBe(error);
  expect(radio(from).checked).toBe(true);
  expect(field().value).toBe(media.text);

  admin.load.mockResolvedValue(null);
  await user.click(radio(to));
  expect(radio(to).checked).toBe(true);
  expect(screen.queryByRole("alert")).toBeNull();
  expect(field().value).toBe("");
  expect(field().readOnly).toBe(false);
});

it.each(["行内", "来源浮层"])("从%s标记有误时提交正在显示的语言", async (entry) => {
  const { user, admin } = setup(english);
  let scope = within(screen.getByRole("region", { name: labels.region }));
  if (entry === "来源浮层") {
    await user.click(scope.getByRole("button", { name: /^简介来源：/ }));
    scope = within(screen.getByRole("dialog", { name: labels.sourceDialog }));
  }
  await user.click(scope.getByRole("button", { name: labels.wrong }));
  expect(admin.reject).toHaveBeenCalledExactlyOnceWith("en");
});

const discardDialog = () => screen.queryByRole("dialog", { name: "放弃未保存的修改？" });
const editor = () => screen.queryByRole("region", { name: labels.editRegion });

it.each(["Esc", "取消按钮"] as const)("没有修改时按 %s 直接关闭，不弹确认", async (how) => {
  const { user, admin, open } = setup();
  admin.load.mockResolvedValue(english.text);
  await open();
  // 改了又改回原样也算没有修改。
  await user.type(field(), "x");
  await user.type(field(), "{Backspace}");
  if (how === "Esc") await user.type(field(), "{Escape}");
  else await user.click(within(editor() as HTMLElement).getByRole("button", { name: labels.cancel }));
  expect(discardDialog()).toBeNull();
  expect(editor()).toBeNull();
});

it.each(["Esc", "取消按钮"] as const)("有未保存的修改时按 %s 先确认：取消后保留草稿，确认后丢弃并关闭", async (how) => {
  const { user, admin, open } = setup();
  await open();
  await user.clear(field());
  await user.type(field(), "没保存的草稿");
  const close = async () => {
    if (how === "Esc") await user.type(field(), "{Escape}");
    else await user.click(within(editor() as HTMLElement).getByRole("button", { name: labels.cancel }));
  };

  await close();
  const dialog = discardDialog();
  if (dialog === null) throw new Error("没有弹出确认");
  expect(within(dialog).getByText("你的修改还没有保存，关闭编辑框后会丢失。")).toBeTruthy();
  expect(editor()).toBeTruthy();
  await user.click(within(dialog).getByRole("button", { name: "取消" }));
  expect(discardDialog()).toBeNull();
  expect(editor()).toBeTruthy();
  expect(field().value).toBe("没保存的草稿");

  await close();
  await user.click(within(discardDialog() as HTMLElement).getByRole("button", { name: "放弃修改" }));
  expect(editor()).toBeNull();
  expect(admin.save).not.toHaveBeenCalled();
  await open();
  expect(field().value).toBe(artistBio.text);
});

it("只有另一种语言有未保存的修改时，关闭也要确认", async () => {
  const { user, admin, open } = setup();
  admin.load.mockResolvedValue(english.text);
  await open();
  await user.click(radio("English"));
  await user.type(field(), " more");
  await user.click(radio("中文"));
  expect(radio("English（有未保存的修改）")).toBeTruthy();
  await user.type(field(), "{Escape}");
  expect(discardDialog()).toBeTruthy();
  expect(editor()).toBeTruthy();
});
