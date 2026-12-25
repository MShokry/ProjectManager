from api import *
import sys
Q=['What are the current delay damages under the main contract, and what is the cap?',
'What is the current Time for Completion of the whole works?',
'What is the latest forecast for the handover of Zone B, and why did it move?',
'What did the Engineer answer in RFI-0137?',
'How much is change order CO-042 and who approved it?',
'What is the unit rate for item BQ-08317?',
'من المكلف بإعادة أعمال العزل المائي في قبو المنطقة D؟ وعلى نفقة مين؟',
'Who is the current chiller supplier and what happened to the first one?',
'When does the tower crane permit expire?',
'When does the advance payment bond expire?',
'What incident happened on site in July 2026?',
'What actions came out of the last progress meeting?',
'What is the total value of all approved change orders?',
'How many invoices are unpaid?',
'What is the policy number of the contractor all risks insurance?',
'ما هي مدة ضمان العيوب في العقد الرئيسي؟',
'How long do we have to send the claim notice for the crane stoppage?']
a,b=int(sys.argv[1]),int(sys.argv[2]); t=time.time()
for q in Q[a:b]:
    if time.time()-t>95: print('STOPPED BEFORE',Q.index(q)); break
    ask(1,q)
