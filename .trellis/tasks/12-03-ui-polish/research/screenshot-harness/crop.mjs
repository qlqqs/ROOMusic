// 用法：node crop.mjs <dirA> <dirB> <outDir> "<name> x y w h" ...  —— 同一区域基线在上、改后在下，原尺寸拼接。
import { chromium } from "playwright";
import fs from "node:fs";
import path from "node:path";
const [dirA, dirB, outDir, ...specs] = process.argv.slice(2);
fs.mkdirSync(outDir, { recursive: true });
const browser = await chromium.launch();
const page = await browser.newPage();
for (const spec of specs) {
  const [name, x, y, w, h] = spec.split(" ");
  const a = fs.readFileSync(path.join(dirA, name)).toString("base64");
  const b = fs.readFileSync(path.join(dirB, name)).toString("base64");
  const png = await page.evaluate(async ([a, b, x, y, w, h]) => {
    const load = (src) => new Promise((ok) => { const i = new Image(); i.onload = () => ok(i); i.src = "data:image/png;base64," + src; });
    const [ia, ib] = await Promise.all([load(a), load(b)]);
    const c = new OffscreenCanvas(w, h * 2 + 6); const g = c.getContext("2d");
    g.fillStyle = "#e00"; g.fillRect(0, 0, w, h * 2 + 6);
    g.drawImage(ia, x, y, w, h, 0, 0, w, h); g.drawImage(ib, x, y, w, h, 0, h + 6, w, h);
    const buf = new Uint8Array(await (await c.convertToBlob({ type: "image/png" })).arrayBuffer()); let s = ""; for (let i = 0; i < buf.length; i += 0x8000) s += String.fromCharCode(...buf.subarray(i, i + 0x8000));
    return btoa(s);
  }, [a, b, +x, +y, +w, +h]);
  const file = name.replace(/\//g, "__").replace(".png", `-${x}-${y}.png`);
  fs.writeFileSync(path.join(outDir, file), Buffer.from(png, "base64"));
  console.log(file);
}
await browser.close();
