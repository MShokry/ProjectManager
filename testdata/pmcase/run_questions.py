from api import *
import sys,csv,io,contextlib
pid,part,ids=int(sys.argv[1]),int(sys.argv[2]),sys.argv[3].split(',') if len(sys.argv)>3 else None
qs=[r for r in csv.DictReader(open(__import__('os').path.join(__import__('os').path.dirname(__file__),'questions.csv'))) if r['id']!='E12']
qs=[r for r in qs if r['id'] in ids] if ids else [r for i,r in enumerate(qs) if i%2==part]
for r in qs:
    api('POST',f'/api/chat/{pid}/reset'); t=time.time()
    with contextlib.redirect_stdout(io.StringIO()): d=ask(pid,r['question'])
    d=d or {}; print(json.dumps({'id':r['id'],'status':d.get('status'),'answer':d.get('answer'),'removed':d.get('removed'),'err':d.get('error'),'cost':d.get('cost_usd'),'s':round(time.time()-t),'warn':sum(bool(c['warning']) for c in d.get('citations',[])),'n':len(d.get('citations',[]))},ensure_ascii=False),flush=True)
