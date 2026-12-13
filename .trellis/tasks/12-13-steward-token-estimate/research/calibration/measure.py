import glob, json, os, sys, random
import tiktoken
from tokenizers import Tokenizer
root = sys.argv[1]; samples = sys.argv[2]
toks = {"o200k": tiktoken.get_encoding("o200k_base")}
for f in sorted(glob.glob(os.path.join(root, "tok", "*.json"))):
    toks[os.path.basename(f)[:-5]] = Tokenizer.from_file(f)
def count(name, t, s):
    return len(t.encode(s)) if name == "o200k" else len(t.encode(s, add_special_tokens=False).ids)
def classes(s):
    letters = digits = runs = punct = space = cjk = other = 0
    inrun = 0
    for ch in s:
        if ch.isascii() and ch.isalpha():
            letters += 1; inrun = 1; continue
        if ch.isascii() and ch.isdigit():
            digits += 1; inrun = 1; continue
        if inrun: runs += 1; inrun = 0
        o = ord(ch)
        if ch == " " or ch == "\n": space += 1
        elif o < 128: punct += 1
        elif 0x2E80 <= o <= 0x9FFF or 0xF900 <= o <= 0xFAFF or 0xFF00 <= o <= 0xFFEF or 0x3000 <= o <= 0x303F: cjk += 1
        else: other += 1
    if inrun: runs += 1
    return dict(letters=letters, digits=digits, runs=runs, punct=punct, space=space, cjk=cjk, other=other)
def current(s):
    est = letters = 0
    for ch in s:
        if ch.isascii() and ch.isalnum(): letters += 1; continue
        est += (letters + 3)//4; letters = 0
        est += (len(ch.encode()) + 1)//2
    return est + (letters+3)//4
corpus = []
for f in sorted(glob.glob(os.path.join(root, "*.json"))):
    corpus.append(("first:" + os.path.basename(f), open(f).read()))
for f in sorted(glob.glob(os.path.join(root, "*.system.txt"))):
    corpus.append(("system:" + os.path.basename(f), open(f).read()))
files = sorted(glob.glob(os.path.join(samples, "**", "*.json"), recursive=True))
random.seed(1)
for f in random.sample(files, 600):
    s = open(f).read()
    try: s = json.dumps(json.loads(s), ensure_ascii=False, separators=(",", ":"))
    except Exception: pass
    if len(s) > 200: corpus.append(("sample:" + os.path.relpath(f, samples), s))
rows = []
for name, s in corpus:
    r = {"name": name, "current": current(s), **classes(s)}
    for tn, t in toks.items(): r[tn] = count(tn, t, s)
    rows.append(r)
json.dump(rows, open(os.path.join(root, "rows.json"), "w"), ensure_ascii=False)
tn = list(toks)
print("name".ljust(34), "cur", *[k[:8].rjust(8) for k in tn])
for r in rows[:12]:
    print(r["name"][:34].ljust(34), r["current"], *[str(r[k]).rjust(8) for k in tn])
