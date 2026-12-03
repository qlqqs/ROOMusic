"""生成改前改后并排的对照页：python3 compare-page.py <输出目录> <标题> <改前说明> <改后说明>。
输出目录里要有 base/、after/ 两套截图与 pixdiff.mjs 产出的 summary.json；只列有变化（差异像素 > 50）的截图，其余计数写在页头。"""
import html, json, sys
D, title, base_note, after_note = sys.argv[1:5]
s = json.load(open(D + "/summary.json"))
sets = {"wide-light": "宽屏 1440 · 浅色", "wide-dark": "宽屏 1440 · 深色", "narrow-light": "窄屏 390 · 浅色"}
changed = [x for x in s if (x.get("n") or 0) > 50]
rows = []
for k, label in sets.items():
    items = [x for x in changed if x["name"].startswith(k + "/")]
    rows.append(f'<h2 id="{k}">{label}<span>{len(items)} 张有变化</span></h2>')
    for x in items:
        n = x["name"]; short = n.split("/")[1][:-4]
        cls = "narrow" if k.startswith("narrow") else "wide"
        rows.append(f'<section class="{cls}"><h3>{html.escape(short)}<span>{x["n"]:,} 像素不同</span></h3><div class="pair"><figure><figcaption>改前</figcaption><img loading="lazy" src="base/{n}" alt="{short} 改前"></figure><figure><figcaption>改后</figcaption><img loading="lazy" src="after/{n}" alt="{short} 改后"></figure></div></section>')
nav = " ".join(f'<a href="#{k}">{v}</a>' for k, v in sets.items())
page = f'''<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>{html.escape(title)} · 截图对照</title>
<style>
:root{{color-scheme:light dark;--bg:#f2f1ee;--fg:#1f1d1a;--muted:#6b665f;--line:#d9d5ce;--accent:#8a5a14}}
@media (prefers-color-scheme:dark){{:root{{--bg:#22201d;--fg:#ece8e1;--muted:#a39d93;--line:#3a3733;--accent:#d9a55a}}}}
body{{margin:0;background:var(--bg);color:var(--fg);font:14px/1.5 system-ui,"PingFang SC","Noto Sans CJK SC",sans-serif}}
header{{position:sticky;top:0;z-index:1;display:flex;gap:16px;align-items:baseline;flex-wrap:wrap;padding:12px 20px;background:var(--bg);border-bottom:1px solid var(--line)}}
header h1{{margin:0;font-size:17px}} header a{{color:var(--accent);text-decoration:none}} header p{{margin:0;color:var(--muted)}}
main{{padding:0 20px 40px}} h2{{margin:32px 0 8px;font-size:16px;scroll-margin-top:60px}} h2 span,h3 span{{margin-left:10px;color:var(--muted);font-weight:400;font-size:12px}}
h3{{margin:20px 0 6px;font-size:13px;font-weight:600}}
.pair{{display:grid;grid-template-columns:1fr 1fr;gap:12px}} .narrow .pair{{grid-template-columns:repeat(2,minmax(0,390px))}}
figure{{margin:0;min-width:0}} figcaption{{color:var(--muted);font-size:12px;margin-bottom:4px}} img{{display:block;width:100%;height:auto;border:1px solid var(--line);border-radius:4px}}
@media (max-width:760px){{.pair,.narrow .pair{{grid-template-columns:1fr}}}}
</style></head><body><header><h1>{html.escape(title)} · 截图对照</h1><nav>{nav}</nav><p>改前 = {html.escape(base_note)}，改后 = {html.escape(after_note)}；共 {len(s)} 张，{len(changed)} 张有变化；接口全部是 e2e 合成数据。</p></header><main>{"".join(rows)}</main></body></html>'''
open(D + "/index.html", "w").write(page)
print(D + "/index.html", len(changed))
