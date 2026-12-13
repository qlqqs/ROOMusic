import json, sys
rows=[r for r in json.load(open(sys.argv[1])) if 'overlay' not in r['name']]
toks=["o200k","deepseek-v3","gemma3","glm-4.5","llama3","mistral","qwen3"]
for r in rows: r['max']=max(r[t] for t in toks)
feats=["letters","digits","runs","punct","space","cjk","other"]
def stats(f):
    rs=sorted(f(r)/r['max'] for r in rows); n=len(rs)
    tot=sum(f(r) for r in rows)/sum(r['max'] for r in rows)
    return f"min={rs[0]:.2f} p1={rs[n//100]:.2f} p5={rs[n//20]:.2f} p50={rs[n//2]:.2f} max={rs[-1]:.2f} total={tot:.2f}"
# 非负最小二乘（相对误差），简单投影梯度
import random
w=[0.25,1,0.3,0.5,0.3,1,1]
X=[[r[f]/r['max'] for f in feats] for r in rows]
for it in range(20000):
    g=[0]*len(w)
    for x in X:
        e=sum(a*b for a,b in zip(w,x))-1
        for i in range(len(w)): g[i]+=2*e*x[i]
    w=[max(0,wi-0.002*gi/len(X)) for wi,gi in zip(w,g)]
print("nnls", {f:round(v,3) for f,v in zip(feats,w)}, stats(lambda r: sum(wi*r[f] for wi,f in zip(w,feats))))
cands={
 "cur": lambda r: r['current'],
 "R1 l/4+d*1+p*0.5+s*0.3+cjk*1+o*1": lambda r: r['letters']/4+r['digits']+r['punct']*0.5+r['space']*0.3+r['cjk']+r['other'],
 "R2 l/4+d*1+runs*0.2+p*0.5+cjk*1+o": lambda r: r['letters']/4+r['digits']+r['runs']*0.2+r['punct']*0.5+r['space']*0.3+r['cjk']+r['other'],
 "R3 l/3+d*1+p*0.5+s*0.3+cjk*1+o*1": lambda r: r['letters']/3+r['digits']+r['punct']*0.5+r['space']*0.3+r['cjk']+r['other'],
 "R4 l/3+d*1+p*0.6+s*0.3+cjk*1.2+o*1": lambda r: r['letters']/3+r['digits']+r['punct']*0.6+r['space']*0.3+r['cjk']*1.2+r['other'],
}
for k,f in cands.items(): print(k.ljust(40), stats(f))
for k in ['first','system','sample']:
    rs=[r for r in rows if r['name'].startswith(k)]
    f=cands["R3 l/3+d*1+p*0.5+s*0.3+cjk*1+o*1"]
    print(k, "R3/max", round(sum(f(r) for r in rs)/sum(r['max'] for r in rs),2), "R3/o200k", round(sum(f(r) for r in rs)/sum(r['o200k'] for r in rs),2))
