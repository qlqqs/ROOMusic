import { changedPassword, chooseMemberAction, memberMenu, memberMenuButton, memberRow } from "./support/account-password";
import { expect, test } from "./support/fixtures";
import { heading } from "./support/locators";
import type { Page } from "@playwright/test";

const membersTable = (page: Page) => page.getByRole("table", { name: "成员列表" });

async function fillForm(page: Page, username: string, password: string, confirmation = password) {
  await page.getByLabel("用户名").fill(username);
  await page.getByLabel("密码", { exact: true }).fill(password);
  await page.getByLabel("确认密码").fill(confirmation);
}

test.describe("成员管理", () => {
  test("新建成员：校验不合规的输入，创建成功后出现在列表，重复用户名显示在字段旁，请求没有幂等键", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    await page.goto("/settings/members");
    await expect(heading(page, "成员")).toBeVisible();
    await page.getByRole("button", { name: "新建成员", exact: true }).click();

    await page.getByRole("button", { name: "创建", exact: true }).click();
    await expect(page.getByText("请输入用户名。")).toBeVisible();
    await expect(page.getByLabel("用户名")).toBeFocused();
    expect(mock.callsTo("POST", "/api/v1/users")).toHaveLength(0);

    await fillForm(page, "newbie", "correct horse battery");
    await page.getByRole("button", { name: "创建", exact: true }).click();
    await expect(page.getByText(/已创建成员“newbie”/)).toBeVisible();
    await expect(membersTable(page).getByRole("row", { name: /newbie/ })).toContainText("成员");
    await expect(page.getByRole("dialog", { name: "新建成员" })).toBeHidden();
    await expect(page.locator("main")).not.toContainText("correct horse battery");
    const [created] = mock.callsTo("POST", "/api/v1/users");
    expect(created?.body).toEqual({ username: "newbie", password: "correct horse battery" });
    expect(created?.idempotencyKey).toBeNull();

    await page.getByRole("button", { name: "新建成员", exact: true }).click();
    await expect(page.getByLabel("用户名")).toHaveValue("");
    await fillForm(page, "listener", "correct horse battery");
    await page.getByRole("button", { name: "创建", exact: true }).click();
    await expect(page.getByText("用户名已存在，请使用其他用户名。")).toBeVisible();
    await expect(page.getByLabel("用户名")).toHaveValue("listener");
  });

  test("停用 → 重新启用 → 撤销会话：停用与撤销要确认，重新启用直接执行", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    await page.goto("/settings/members");
    const row = (name: string) => membersTable(page).getByRole("row", { name: new RegExp(name) });

    await chooseMemberAction(page, "listener", "停用…");
    const dialog = page.getByRole("dialog", { name: "停用成员“listener”？" });
    await expect(dialog.getByText("停用后，该成员将立即退出登录，之后可以重新启用。", { exact: true })).toBeVisible();
    await dialog.getByRole("button", { name: "停用成员" }).click();
    await expect(page.getByText(/已停用成员“listener”/)).toBeVisible();
    await expect(row("listener")).toContainText("已停用");
    expect(mock.callsTo("PATCH", /\/users\/[^/]+$/)[0]?.body).toEqual({ disabled: true });

    await chooseMemberAction(page, "listener", "重新启用");
    await expect(page.getByText(/已重新启用成员“listener”/)).toBeVisible();
    await expect(row("listener")).toContainText("启用");
    await expect(page.getByRole("dialog")).toHaveCount(0);

    await chooseMemberAction(page, "listener", "退出所有设备…");
    await page.getByRole("dialog", { name: "让成员“listener”退出所有设备？" }).getByRole("button", { name: "退出所有设备" }).click();
    await expect(page.getByText(/成员“listener”已退出所有设备/)).toBeVisible();
    expect(mock.callsTo("POST", /\/sessions\/revoke$/)).toHaveLength(1);
  });

  test("对自己的操作：对话框先提示；停用最后一个管理员被拒绝（409）且会话保留", async ({ page, backend }) => {
    await backend.start({ signedInAs: "curator" });
    await page.goto("/settings/members");
    await chooseMemberAction(page, "curator", "停用…");
    const dialog = page.getByRole("dialog", { name: "停用成员“curator”？" });
    await expect(dialog).toContainText("这是你自己的账号，确认后你将立即退出登录。");
    await dialog.getByRole("button", { name: "停用成员" }).click();
    await expect(page.getByRole("alert").filter({ hasText: "不能停用最后一个管理员" })).toBeVisible();
    await expect(heading(page, "成员")).toBeVisible();
  });

  test("停用自己（还有别的管理员）：会话被撤销，随后回到登录页", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    mock.users = [...mock.users, { id: "00000000-0000-4000-8000-0000000000aa", username: "second", role: "admin", disabled: false, created_at: "2026-01-01T00:00:00Z" }];
    await page.goto("/settings/members");
    await chooseMemberAction(page, "curator", "停用…");
    await page.getByRole("dialog").getByRole("button", { name: "停用成员" }).click();
    await expect(heading(page, "登录")).toBeVisible();
    await expect(page.getByRole("table", { name: "成员列表" })).toHaveCount(0);
  });
});

test.describe("账户密码：管理员重置", () => {
  for (const { username, disabled } of [{ username: "listener", disabled: false }, { username: "archivist", disabled: true }]) {
    test(`重置${disabled ? "停用" : "启用"}成员密码，自己无入口且请求只有password无幂等键`, async ({ page, backend }) => {
      const mock = await backend.start({ signedInAs: "curator" });
      await page.goto("/settings/members");
      await memberMenuButton(page, "curator").click();
      await expect(memberMenu(page, "curator").getByRole("menuitem", { name: /重置/ })).toHaveCount(0);
      await page.keyboard.press("Escape");
      const row = memberRow(page, username);
      await memberMenuButton(page, username).click();
      await expect(memberMenu(page, username).getByRole("menuitem")).toHaveCount(disabled ? 2 : 3);
      await memberMenu(page, username).getByRole("menuitem", { name: "重置密码…", exact: true }).click();
      const dialog = page.getByRole("dialog", { name: `重置“${username}”的密码`, exact: true });
      await expect(dialog).toContainText(disabled ? "该成员仍处于停用状态，重新启用后才能登录。" : "该成员需要使用新密码重新登录。");
      await dialog.getByLabel("新密码", { exact: true }).fill(changedPassword);
      await dialog.getByLabel("确认新密码", { exact: true }).fill(changedPassword);
      await dialog.getByRole("button", { name: "重置密码", exact: true }).click();
      await expect(dialog).toBeHidden();
      await expect(page.getByRole("status").filter({ hasText: `已重置成员“${username}”的密码` })).toBeVisible();
      await expect(row).toContainText(disabled ? "已停用" : "启用");
      expect(mock.users.find((user) => user.username === username)?.disabled).toBe(disabled);
      const calls = mock.callsTo("POST", /\/users\/[^/]+\/password$/);
      expect(calls).toHaveLength(1);
      expect(calls[0]?.path).toBe(`/api/v1/users/${mock.users.find((user) => user.username === username)?.id}/password`);
      expect(calls[0]?.body).toEqual({ password: changedPassword });
      expect(calls[0]?.idempotencyKey).toBeNull();
      await expect(page.locator("body")).not.toContainText(changedPassword);
      await expect(heading(page, "成员")).toBeVisible();
      expect(mock.session).toBe("curator");
    });
  }

  test("重置密码本地校验与取消，不向服务器发送密码", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    await page.goto("/settings/members");
    // 对话框关闭后焦点回到行尾的“更多”按钮。
    const trigger = memberMenuButton(page, "listener");
    await chooseMemberAction(page, "listener", "重置密码…");
    const dialog = page.getByRole("dialog", { name: "重置“listener”的密码", exact: true });
    for (const { password, confirmation, field, error } of [
      { password: "x".repeat(11), confirmation: "x".repeat(11), field: "新密码", error: "密码至少需要 12 位。" },
      { password: "x".repeat(73), confirmation: "x".repeat(73), field: "新密码", error: "密码最多 72 位。" },
      { password: "new-password-中文", confirmation: "new-password-中文", field: "新密码", error: "密码只能使用英文字母、数字和符号。" },
      { password: changedPassword, confirmation: "different-password", field: "确认新密码", error: "两次输入的密码不一致。" },
    ]) {
      await dialog.getByLabel("新密码", { exact: true }).fill(password);
      await dialog.getByLabel("确认新密码", { exact: true }).fill(confirmation);
      await dialog.getByRole("button", { name: "重置密码", exact: true }).click();
      await expect(dialog.getByText(error, { exact: true })).toBeVisible();
      await expect(dialog.getByLabel(field, { exact: true })).toBeFocused();
      expect(mock.callsTo("POST", /\/users\/[^/]+\/password$/)).toHaveLength(0);
    }
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(trigger).toBeFocused();
    await chooseMemberAction(page, "listener", "重置密码…");
    await expect(dialog.getByLabel("新密码", { exact: true })).toHaveValue("");
    await expect(dialog.getByLabel("确认新密码", { exact: true })).toHaveValue("");
  });
});
