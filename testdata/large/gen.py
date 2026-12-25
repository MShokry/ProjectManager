import random,os,zipfile,csv,io,datetime as D
from email.message import EmailMessage
random.seed(7); O='../src/'; 
for d in ('contract','minutes','reports','emails','rfi','changes','invoices','daily','registers','letters','boq'): os.makedirs(O+d,exist_ok=True)
W='xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"'
CT='<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/></Types>'
R='<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">%s</Relationships>'
T='http://schemas.openxmlformats.org/officeDocument/2006/relationships/'
rel=lambda i,t,x:f'<Relationship Id="{i}" Type="{T}{t}" Target="{x}"/>'
esc=lambda s:str(s).replace('&','&amp;').replace('<','&lt;')
def z(n,f):
    with zipfile.ZipFile(O+n,'w',zipfile.ZIP_DEFLATED) as a:
        a.writestr('[Content_Types].xml',CT); [a.writestr(k,v) for k,v in f.items()]
def docx(n,ps): z(n,{'_rels/.rels':R%rel('r1','officeDocument','word/document.xml'),'word/document.xml':f'<w:document {W}><w:body>'+''.join((f'<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr>' if h else '<w:p>')+f'<w:r><w:t>{esc(t)}</w:t></w:r></w:p>' for h,t in ps)+'</w:body></w:document>'})
def xlsx(n,sheets):
    M='xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"'
    f={'_rels/.rels':R%rel('r1','officeDocument','xl/workbook.xml'),'xl/workbook.xml':f'<workbook {M} xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>'+''.join(f'<sheet name="{k}" sheetId="{i+1}" r:id="r{i+1}"/>' for i,k in enumerate(sheets))+'</sheets></workbook>','xl/_rels/workbook.xml.rels':R%''.join(rel(f'r{i+1}','worksheet',f'worksheets/sheet{i+1}.xml') for i in range(len(sheets)))}
    for i,rows in enumerate(sheets.values()):
        f[f'xl/worksheets/sheet{i+1}.xml']=f'<worksheet {M}><sheetData>'+''.join(f'<row r="{r+1}">'+''.join((f'<c r="{chr(65+c)}{r+1}"><v>{v}</v></c>' if isinstance(v,(int,float)) else f'<c r="{chr(65+c)}{r+1}" t="inlineStr"><is><t>{esc(v)}</t></is></c>') for c,v in enumerate(row))+'</row>' for r,row in enumerate(rows))+'</sheetData></worksheet>'
    z(n,f)
def pdf(n,pages):
    ob=[]; kids=' '.join(f'{4+2*i} 0 R' for i in range(len(pages)))
    ob+=['<</Type/Catalog/Pages 2 0 R>>',f'<</Type/Pages/Kids[{kids}]/Count {len(pages)}>>','<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>']
    for i,p in enumerate(pages):
        s='BT /F1 10 Tf 50 780 Td 13 TL '+' '.join('('+l.replace('\\','').replace('(','\\(').replace(')','\\)')+") '" for l in p)+' ET'
        ob+=[f'<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Resources<</Font<</F1 3 0 R>>>>/Contents {5+2*i} 0 R>>',f'<</Length {len(s)}>>stream\n{s}\nendstream']
    b='%PDF-1.4\n'; off=[]
    for i,o in enumerate(ob): off.append(len(b)); b+=f'{i+1} 0 obj{o}endobj\n'
    x=len(b); b+=f'xref\n0 {len(ob)+1}\n0000000000 65535 f \n'+''.join(f'{o:010d} 00000 n \n' for o in off)+f'trailer<</Size {len(ob)+1}/Root 1 0 R>>\nstartxref\n{x}\n%%EOF'
    open(O+n,'wb').write(b.encode('latin1'))
start=D.date(2025,1,6); last=D.date(2026,12,21)
P=['Salma Idris','Hatem Rashed','Julia Brandt','Omar Lotfy','Priya Nair','Adel Mourad','Victor Lang','Mona Farid']; Zs='ABCDEFGH'; TR=['excavation','piling','formwork','rebar','concrete pour','blockwork','waterproofing','HVAC ducting','fire alarm cabling','facade panels','lift shafts','road base','drainage','landscaping']
fill=lambda:random.choice(['{p} reported that {t} in Zone {z} reached {n} percent.','{p} asked for the updated method statement for {t} in Zone {z}.','Delay in {t} at Zone {z} may lead to a penalty discussion; {p} will review.','The team agreed to keep the {t} crew in Zone {z} until the next review.','{p} noted that material for {t} is stored near Zone {z}.','Handover documents for {t} in Zone {z} are being prepared by {p}.','Quality checks on {t} in Zone {z} found {n} minor remarks.']).format(p=random.choice(P),t=random.choice(TR),z=random.choice(Zs),n=random.randint(3,97))
afill=lambda:random.choice(['أفاد {p} بأن نسبة إنجاز أعمال المنطقة {z} بلغت {n} بالمئة.','طلب {p} تحديث خطة العمل للمنطقة {z}.','ناقش الفريق احتمال تأخر الأعمال في المنطقة {z} وأثره على الغرامة.','اتفق الفريق على مراجعة مواد المنطقة {z} الأسبوع القادم.']).format(p=random.choice(['سلمى إدريس','حاتم راشد','عمر لطفي','منى فريد']),z=random.choice(Zs),n=random.randint(3,97))
# contract 90 clauses + amendments + subcontracts
cl=[(1,'Marina District Main Contract'),(0,'Contract no. MD-2025-001 between Alder Bay Development (Employer) and Corvane Construction (Contractor), signed on 6 January 2025.')]
sp={14:('Delay damages','The Contractor shall pay delay damages of 0.10 percent of the Contract Price per day of delay, capped at 10 percent of the Contract Price.'),22:('Defects liability','The defects liability period is 24 months from the taking-over certificate of each zone.'),31:('Notice of claims','The Contractor shall give notice of any claim within 28 days of becoming aware of the event; otherwise the right to the claim is lost.'),37:('Contract Price','The Contract Price is 412,600,000 USD.'),45:('Completion','The Time for Completion of the whole Works is 30 November 2027.')}
for i in range(1,91):
    h,t=sp.get(i,(f'General provision {i}','The parties shall cooperate on '+random.choice(TR)+' and keep records as the Engineer requires. '+' '.join(f'The Contractor shall submit documents on {random.choice(TR)} within {random.randint(5,30)} days of request.' for _ in range(4))))
    cl+=[(1,f'Clause {i} {h}'),(0,t)]
docx('contract/Main Contract MD-2025-001.docx',cl)
docx('contract/Amendment No 1.docx',[(1,'Amendment No. 1 to MD-2025-001'),(0,'Dated 3 June 2025. Clause 45 is changed: the Time for Completion is extended to 31 January 2028.')])
docx('contract/Amendment No 2.docx',[(1,'Amendment No. 2 to MD-2025-001'),(0,'Dated 18 February 2026. Clause 14 is replaced: delay damages are 0.15 percent of the Contract Price per day of delay, capped at 8 percent of the Contract Price. All other clauses stay unchanged.')])
for i in range(1,26): docx(f'contract/Subcontract {i:02d} {random.choice(TR)}.docx',[(1,f'Subcontract SC-{i:02d}'),(0,f'The subcontractor pays delay damages of 0.{random.randint(20,50)} percent per day, capped at {random.randint(5,12)} percent of the subcontract price. The defects liability period is {random.choice([12,18,36])} months.')]+[(0,fill()) for _ in range(12)])
# weekly minutes
fc=[D.date(2027,3,15),D.date(2027,5,2),D.date(2027,6,20),D.date(2027,8,9)]; w=0; d=start
while d<=last:
    f=fc[min(3,w//27)]; z_=f'The current forecast for the handover of Zone B is {f.day} {f:%B %Y}.'
    b=[(1,f'Progress meeting no. {w+1}'),(0,f'Date: {d.day} {d:%B %Y}. Present: '+', '.join(random.sample(P,4)))]+[(0,fill()) for _ in range(22)]
    if w%3==0: b.insert(9,(0,z_))
    if d==last: b=[(1,f'Progress meeting no. {w+1}'),(0,'Date: 21 December 2026. Present: Salma Idris, Omar Lotfy, Mona Farid'),(0,'The forecast for the handover of Zone B moved to 27 September 2027 because the chiller delivery is late.'),(0,'Action: Omar Lotfy submits the recovery plan by 11 January 2027.'),(0,'Action: Mona Farid sends the claim notice for the crane stoppage by 4 January 2027.')]+[(0,fill()) for _ in range(12)]
    docx(f'minutes/{d} progress meeting {w+1:03d}.docx',b)
    a=[f'# محضر اجتماع الموقع رقم {w+1}',f'التاريخ {d}']+[afill() for _ in range(12)]
    if w==71: a.insert(6,'تم تكليف طارق سليمان بإعادة أعمال العزل المائي في قبو المنطقة D على نفقة المقاول الباطن.')
    open(O+f'minutes/{d} محضر الموقع {w+1:03d}.md','w').write('\n\n'.join(a)); w+=1; d+=D.timedelta(7)
# monthly reports pdf
for m in range(24):
    y,mo=2025+m//12,m%12+1; pdf(f'reports/{y}-{mo:02d} monthly report.pdf',[[f'Marina District monthly report {y}-{mo:02d} page {p+1}']+[fill() for _ in range(45)] for p in range(18)])
# emails
sup={60:'We appoint Frostline as the chiller supplier for all zones.',190:'Frostline cannot meet the capacity test. We terminate the chiller order with Frostline.',215:'The new chiller supplier is Borealis Cooling. Delivery is planned for 14 May 2027.',240:'The advance payment bond AP-3391 expires on 28 February 2027 and must be extended before that date.'}
for i in range(300):
    m=EmailMessage(); dd=start+D.timedelta(int(i*2.35)); m['From']=random.choice(P).replace(' ','.').lower()+'@corvane.example'; m['To']='pm@corvane.example'; m['Date']=dd.strftime('%a, %d %b %Y 09:00:00 +0000'); m['Subject']='Chiller supply' if i in(60,190,215) else 'Advance payment bond' if i==240 else f'Zone {random.choice(Zs)} {random.choice(TR)}'
    m.set_content((sup.get(i,'')+'\n'+'\n'.join(fill() for _ in range(6))).strip()); open(O+f'emails/{dd} mail {i:03d}.eml','wb').write(m.as_bytes())
for i in range(1,221):
    q=f'# RFI-{i:04d}\n\nQuestion: confirm the detail for {random.choice(TR)} in Zone {random.choice(Zs)}.\n\nAnswer by the Engineer: use drawing S-{random.randint(100,999)} revision {random.choice("ABCD")}.\n'
    if i==137: q='# RFI-0137\n\nQuestion: which grout is allowed under the pump bases in Zone F?\n\nAnswer by the Engineer: use Denscrete 80 non-shrink grout, minimum thickness 35 mm.\n'
    open(O+f'rfi/RFI-{i:04d}.md','w').write(q)
tot=0;rej=0
for i in range(1,61):
    a=random.randint(12,900)*1000; st='Approved' if random.random()<.7 else 'Rejected'; by=random.choice(P)
    if i==42: a,st,by=318500,'Approved','Julia Brandt'
    if st=='Approved': tot+=a
    open(O+f'changes/CO-{i:03d}.txt','w').write(f'Change order CO-{i:03d}\nSubject: {random.choice(TR)} Zone {random.choice(Zs)}\nAmount: {a:,} USD\nStatus: {st}\nDecided by: {by}\n')
unpaid=0
for i in range(1,121):
    a=random.randint(100,9000)*1000; dd=start+D.timedelta(i*5); paid=random.random()<.85; unpaid+=not paid
    open(O+f'invoices/INV-{i:04d}.txt','w').write(f'Invoice INV-{i:04d}\nDate: {dd}\nAmount: {a:,} USD\nPayment status: {"Paid" if paid else "UNPAID"}\n')
d=start
for i in range(500):
    t=[f'# Daily site log {d}']+[fill() for _ in range(8)]
    if d==D.date(2026,7,14): t.insert(4,'Incident: a scaffold board fell in Zone G at 10:40. One worker, Karam Aziz, had a minor hand injury. Work stopped for three hours.')
    open(O+f'daily/{d} site log.md','w').write('\n\n'.join(t)); d+=D.timedelta(1)
    if (d.weekday()==6): d+=D.timedelta(1)
for k in range(12): xlsx(f'registers/Risk register v{k+1:02d}.xlsx',{'Risks':[['ID','Risk','Owner','Score']]+[[f'R-{j:03d}',f'{random.choice(TR)} delay in Zone {random.choice(Zs)}',random.choice(P),random.randint(1,25)] for j in range(1,151)]})
rows=[['Item code','Description','Unit','Quantity','Unit rate USD']]
for j in range(1,12001): rows.append([f'BQ-{j:05d}',f'{random.choice(TR)} type {random.randint(1,400)}',random.choice(['m2','m3','pcs','m']),random.randint(1,5000),round(random.uniform(2,900),2)])
rows[8317]=['BQ-08317','Acoustic louvre screen, plant room','m2',640,287.45]; xlsx('boq/Bill of quantities.xlsx',{'BOQ':rows})
open('truth.txt','w').write(f'approved total {tot:,}; unpaid invoices {unpaid}; minutes {w}\n'); print(open('truth.txt').read())
