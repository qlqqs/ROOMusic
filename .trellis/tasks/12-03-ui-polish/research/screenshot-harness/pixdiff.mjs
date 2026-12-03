// 用法：node pixdiff.mjs <dirA> <dirB> <list.txt> <outDir>  —— 逐像素比对同名截图，输出 summary.json 与差异图（A | B | 标红差异）。
import { chromium } from "playwright";
import fs from "node:fs";
import path from "node:path";
const [dirA, dirB, list, outDir] = process.argv.slice(2);
fs.mkdirSync(outDir, { recursive: true });
const names = fs.readFileSync(list, "utf8").split("\n").map((s) => s.trim().replace(/^\.\//, "")).filter(Boolean);
const browser = await chromium.launch();
const page = await browser.newPage();
await page.setContent("<html><body></body></html>");
const summary = [];
for (const name of names) {
  const a = fs.readFileSync(path.join(dirA, name)).toString("base64");
  const b = fs.existsSync(path.join(dirB, name)) ? fs.readFileSync(path.join(dirB, name)).toString("base64") : null;
  if (b === null) { summary.push({ name, missing: true }); continue; }
  const r = await page.evaluate(async ([a, b]) => {
    const load = (src) => new Promise((ok) => { const i = new Image(); i.onload = () => ok(i); i.src = "data:image/png;base64," + src; });
    const [ia, ib] = await Promise.all([load(a), load(b)]);
    const w = Math.max(ia.width, ib.width), h = Math.max(ia.height, ib.height);
    const ca = new OffscreenCanvas(w, h).getContext("2d"); ca.drawImage(ia, 0, 0);
    const cb = new OffscreenCanvas(w, h).getContext("2d"); cb.drawImage(ib, 0, 0);
    const da = ca.getImageData(0, 0, w, h).data, db = cb.getImageData(0, 0, w, h).data;
    let n = 0, x0 = w, y0 = h, x1 = -1, y1 = -1;
    const out = new OffscreenCanvas(w * 3, h); const co = out.getContext("2d");
    co.drawImage(ia, 0, 0); co.drawImage(ib, w, 0); co.globalAlpha = 0.25; co.drawImage(ib, 2 * w, 0); co.globalAlpha = 1;
    const ov = co.getImageData(2 * w, 0, w, h);
    for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) {
      const k = (y * w + x) * 4;
      const d = Math.abs(da[k] - db[k]) + Math.abs(da[k + 1] - db[k + 1]) + Math.abs(da[k + 2] - db[k + 2]);
      if (d > 30) { n++; if (x < x0) x0 = x; if (y < y0) y0 = y; if (x > x1) x1 = x; if (y > y1) y1 = y; ov.data[k] = 255; ov.data[k + 1] = 0; ov.data[k + 2] = 0; ov.data[k + 3] = 255; }
    }
    co.putImageData(ov, 2 * w, 0);
    const blob = await out.convertToBlob({ type: "image/png" });
    const buf = new Uint8Array(await blob.arrayBuffer()); let s = ""; for (let i = 0; i < buf.length; i += 0x8000) s += String.fromCharCode(...buf.subarray(i, i + 0x8000));
    return { w, h, sizeA: [ia.width, ia.height], sizeB: [ib.width, ib.height], n, box: n ? [x0, y0, x1, y1] : null, png: btoa(s) };
  }, [a, b]);
  const file = name.replace(/\//g, "__");
  if (r.n > 0) fs.writeFileSync(path.join(outDir, file), Buffer.from(r.png, "base64"));
  summary.push({ name, n: r.n, box: r.box, sizeA: r.sizeA, sizeB: r.sizeB, diff: r.n > 0 ? file : null });
}
await browser.close();
fs.writeFileSync(path.join(outDir, "summary.json"), JSON.stringify(summary, null, 1));
for (const s of summary) console.log(s.name, s.missing ? "MISSING" : `${s.n}px`, s.box ? s.box.join(",") : "", s.sizeA?.join("x") === s.sizeB?.join("x") ? "" : `size ${s.sizeA} -> ${s.sizeB}`);
