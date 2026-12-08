import { personalTrack } from "../src/test/personal-data";
import { expectNoHorizontalOverflow } from "./support/checks";
import { expect, test } from "./support/fixtures";
import { expectPanelFits, groupScreenshots, playerArea } from "./support/group-panel";

const playbackApi = "/api/v1/me/playback";
const layouts = [
  { width: 390, colorScheme: "light" },
  { width: 1440, colorScheme: "light" },
  { width: 1440, colorScheme: "dark" },
] as const;

for (const { width, colorScheme } of layouts) {
  test(`${width}px ${colorScheme}：AirPlay 编组筛选候选、加入成员、保存同步微调并移出`, async ({ page, backend }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.emulateMedia({ colorScheme });
    const mock = await backend.start({ signedInAs: "listener" });
    mock.zones.seedLocal(personalTrack(841, { title: "本机合成曲目" }));
    const addDevice = (name: string, number: number, kind: "airplay" | "slimproto") => mock.zones.addDevice({
      name, online: true, kind, track: personalTrack(number, { title: `${name}的合成曲目` }),
      upnp: { max_sample_rate: kind === "airplay" ? 44100 : 48000, format_declared: true, occupied_by: null },
    });
    const living = addDevice("客厅 AirPlay", 842, "airplay");
    const study = addDevice("书房 AirPlay", 843, "airplay");
    addDevice("厨房 AirPlay", 844, "airplay");
    addDevice("卧室 SlimProto", 845, "slimproto");
    const membersApi = `${playbackApi}/zones/${living.zoneId}/group/members`;
    const delayApi = `${playbackApi}/devices/${study.deviceId}/sync-delay`;
    const suffix = `${width}${colorScheme === "dark" ? "-dark" : ""}`;

    await page.goto("/settings/playback");
    await expect(page.locator("html")).toHaveAttribute("data-theme", colorScheme);
    await page.evaluate(() => document.fonts.ready.then(() => undefined));
    const player = await playerArea(page, width);
    const picker = page.getByRole("dialog", { name: "播放设备", exact: true });
    await player.getByRole("button", { name: "播放设备", exact: true }).click();
    await expect(picker.getByRole("button", { name: /卧室 SlimProto/ })).toBeVisible();
    await picker.getByRole("button", { name: /客厅 AirPlay/ }).click();
    await expect(picker).toBeHidden();

    await player.getByRole("button", { name: "正在控制：客厅 AirPlay", exact: true }).click();
    const leaderActions = picker.getByRole("group", { name: "客厅 AirPlay的操作" });
    await leaderActions.getByRole("button", { name: "编组", exact: true }).click();
    const panel = page.getByRole("dialog", { name: "编组：客厅 AirPlay", exact: true });
    const members = panel.getByRole("region", { name: "组内设备" });
    const candidates = panel.getByRole("region", { name: "可以加入" });
    await expect(members.getByRole("listitem")).toHaveCount(1);
    await expect(candidates.getByRole("button")).toHaveCount(2);
    await expect(candidates.getByRole("button", { name: "加入“厨房 AirPlay”" })).toBeVisible();
    await expect(candidates.getByText("卧室 SlimProto", { exact: true })).toHaveCount(0);
    await candidates.getByRole("button", { name: "加入“书房 AirPlay”" }).click();
    await expect(members.getByRole("listitem")).toHaveCount(2);
    await expect(members.getByRole("listitem").filter({ hasText: "书房 AirPlay" })).toContainText("等待下一首");
    expect(mock.callsTo("POST", membersApi).map(({ body }) => body)).toEqual([{ device_id: study.deviceId, takeover: false }]);

    const delay = members.getByRole("spinbutton", { name: "“书房 AirPlay”的同步微调（毫秒）" });
    await expect(delay).toHaveValue("0");
    await delay.fill("-35");
    await delay.press("Enter");
    await expect.poll(() => mock.zones.deviceOf(study.deviceId)?.sync_delay_ms).toBe(-35);
    expect(mock.callsTo("PUT", delayApi).map(({ body }) => body)).toEqual([{ sync_delay_ms: -35 }]);
    await expect(delay).not.toHaveAttribute("aria-busy", "true");
    await expect(delay).toHaveValue("-35");

    await expectPanelFits(panel);
    await expectNoHorizontalOverflow(page, `AirPlay 编组面板 ${suffix}`);
    await page.screenshot({ path: `${groupScreenshots}/airplay-group-panel-${suffix}.png`, animations: "disabled" });

    await panel.getByRole("button", { name: "关闭", exact: true }).click();
    await expect(panel).toBeHidden();
    await expect(leaderActions.getByRole("button", { name: "编组（2 台）" })).toBeVisible();
    await expect(picker.getByText("在“客厅 AirPlay”的编组中", { exact: true })).toBeVisible();
    await expectPanelFits(picker.getByRole("list"));
    await expectNoHorizontalOverflow(page, `AirPlay 设备列表 ${suffix}`);
    await page.screenshot({ path: `${groupScreenshots}/airplay-group-device-list-${suffix}.png`, animations: "disabled" });

    await picker.getByRole("group", { name: "书房 AirPlay的操作" }).getByRole("button", { name: "移出组", exact: true }).click();
    await expect(picker.getByRole("button", { name: /书房 AirPlay/ })).toBeVisible();
    await expect(leaderActions.getByRole("button", { name: "编组", exact: true })).toBeVisible();
    expect(mock.callsTo("DELETE", `${membersApi}/${study.deviceId}`)).toHaveLength(1);
    expect(mock.zones.deviceOf(study.deviceId)?.group).toBeUndefined();
  });
}
