import { personalTrack } from "../src/test/personal-data";
import { expectNoHorizontalOverflow } from "./support/checks";
import { expect, test } from "./support/fixtures";
import { expectPanelFits, groupScreenshots, playerArea } from "./support/group-panel";

const layouts = [
  { width: 390, colorScheme: "light" },
  { width: 1440, colorScheme: "light" },
  { width: 1440, colorScheme: "dark" },
] as const;

for (const { width, colorScheme } of layouts) {
  test(`${width}px ${colorScheme}：Sonos 原生组加入 HomePod 后切换到 AirPlay`, async ({ page, backend }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.emulateMedia({ colorScheme });
    const mock = await backend.start({ signedInAs: "listener" });
    mock.zones.seedLocal(personalTrack(851, { title: "本机合成曲目" }));
    const addDevice = (name: string, number: number, kind: "sonos" | "airplay") => mock.zones.addDevice({
      name, online: true, kind, groupProtocols: kind === "sonos" ? ["sonos", "airplay"] : ["airplay"],
      track: personalTrack(number, { title: `${name}的合成曲目` }),
      upnp: { max_sample_rate: kind === "sonos" ? 48000 : 44100, format_declared: true, occupied_by: null },
    });
    const living = addDevice("客厅音箱", 852, "sonos");
    const study = addDevice("书房音箱", 853, "sonos");
    const homePod = addDevice("卧室 HomePod", 854, "airplay");
    mock.zones.seedGroup(living.zoneId, [{ deviceId: study.deviceId, state: "active" }]);
    const suffix = `${width}${colorScheme === "dark" ? "-dark" : ""}`;

    await page.goto("/settings/playback");
    await expect(page.locator("html")).toHaveAttribute("data-theme", colorScheme);
    await page.evaluate(async () => { await document.fonts.ready; });
    const player = await playerArea(page, width);
    const picker = page.getByRole("dialog", { name: "播放设备", exact: true });
    await player.getByRole("button", { name: "播放设备", exact: true }).click();
    await picker.getByRole("button", { name: /客厅音箱/ }).click();
    await expect(picker).toBeHidden();
    await player.getByRole("button", { name: "正在控制：客厅音箱", exact: true }).click();

    for (const name of ["客厅音箱", "书房音箱"]) {
      const row = picker.getByRole("listitem").filter({ has: page.getByText(name, { exact: true }) });
      await expect(row).toHaveCount(1);
      await expect(row.getByText("Sonos", { exact: true })).toBeVisible();
    }
    await expect(picker.getByText("Sonos", { exact: true })).toHaveCount(2);
    await expect(picker.getByText("在“客厅音箱”的编组中", { exact: true })).toBeVisible();
    await expectPanelFits(picker.getByRole("list"));
    await expectNoHorizontalOverflow(page, `Sonos 设备列表 ${suffix}`);
    await page.screenshot({ path: `${groupScreenshots}/sonos-group-device-list-${suffix}.png`, animations: "disabled" });

    await picker.getByRole("group", { name: "客厅音箱的操作" }).getByRole("button", { name: "编组（2 台）" }).click();
    const panel = page.getByRole("dialog", { name: "编组：客厅音箱", exact: true });
    const members = panel.getByRole("region", { name: "组内设备" });
    const candidates = panel.getByRole("region", { name: "可以加入" });
    const sonos = members.getByText(/^同步方式：\s*Sonos$/);
    await expect(sonos).toBeVisible();
    await expect(members.getByRole("listitem")).toHaveCount(2);
    await expect(members.getByRole("spinbutton")).toHaveCount(0);
    await sonos.hover();
    await expect(panel.getByText("由 Sonos 自行同步各房间", { exact: true })).toBeVisible();

    const candidate = candidates.getByRole("listitem").filter({ hasText: "卧室 HomePod" });
    const join = candidate.getByRole("button", { name: "加入“卧室 HomePod”" });
    // 切换提示是名字下方的常显文字，触屏也能看到。
    await expect(candidate.getByText("加入后改用 AirPlay 同步，会短暂停顿", { exact: true })).toBeVisible();
    await expectPanelFits(panel);
    await expectNoHorizontalOverflow(page, `Sonos 编组面板 ${suffix}`);
    await page.screenshot({ path: `${groupScreenshots}/sonos-group-panel-${suffix}.png`, animations: "disabled" });

    await join.click();
    await expect(members.getByText(/^同步方式：\s*AirPlay$/)).toBeVisible();
    await expect(sonos).toHaveCount(0);
    await expect(members.getByRole("listitem")).toHaveCount(3);
    await expect(members.getByRole("spinbutton")).toHaveCount(3);
    await expect(members.getByRole("spinbutton", { name: "“书房音箱”的同步微调（毫秒）" })).toHaveValue("0");
    expect(mock.callsTo("POST", `/api/v1/me/playback/zones/${living.zoneId}/group/members`).map(({ body }) => body)).toEqual([{ device_id: homePod.deviceId, takeover: false }]);
  });
}
