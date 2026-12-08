from http.server import ThreadingHTTPServer, SimpleHTTPRequestHandler
from pathlib import Path
from urllib.parse import urlsplit, parse_qs
import json, time, copy, threading

BASE=Path(__file__).resolve().parent
DIST=BASE.parent.parent/'new-api/web/dist'
LOCK=threading.Lock()
SCENARIO='normal'
COUNTERS={'status_reads':0,'replay_requests':0}

STATUS={
 'node_name':'qa-gateway-east', 'sampled_at':1796688000,
 'accounting':{'enabled':True,'consumer_running':False,'enqueued':12457,'applied':12324,'duplicates':12,'direct_fallbacks':3,'failures':2,'lost':0,'dead_letters':2,'hold_fail_open':4,'hold_release_errors':0,'pending':0,'stream_length':0,'last_commit_unix':1796687999,'committed_batches':128,'committed_events':12324,'commit_duration_ns':320000000,'subscription_period_skips':1},
 'display_logs':{'accepted':12500,'written':12496,'dropped':1,'failed':1,'batches':108,'failed_batches':1,'pending':2,'buffered_bytes':40960,'last_error_at':1796687990},
 'tasks':{'unknown_delivery_estimates':2},
 'configuration':{'workers':4,'batch_size':128,'flush_interval_ms':20,'stream_max_length':500000,'balance_cache_ms':1000,'hold_ttl_seconds':600,'output_estimate_tokens':131072},
 'main_pool':{'max_open':64,'open':8,'in_use':2,'idle':6,'wait_count':11,'wait_duration_ms':12},
 'log_pool':{'max_open':8,'open':4,'in_use':1,'idle':3,'wait_count':2,'wait_duration_ms':4},
 'storage':{'main_database_type':'postgres','log_database_type':'clickhouse','log_database_separate':True,'redis_enabled':True,'shadow_projection_enabled':False},
 'queue':{'available':True,'sampled_at':1796688000,'stream_length':913,'pending':27,'dead_letters':2}
}
EVENTS=[
 {'id':'1796687999000-0','attempts':'3','error':'database unavailable','event':{'event_id':'qa-request-charge-001:final','request_id':'qa-request-charge-001','user_id':7,'token_id':8,'quota':750000,'funding_source':'wallet','model_name':'gpt-qa-synthetic','created_at':1796687999,'adjustment':False}},
 {'id':'1796687999000-1','attempts':'5','error':'transient transaction timeout; retry required','event':{'event_id':'qa-request-refund-002:adjustment:1','request_id':'qa-request-refund-002','user_id':9,'token_id':10,'quota':-500000,'funding_source':'wallet','model_name':'gpt-qa-synthetic','created_at':1796687998,'adjustment':True}}
]
rows=copy.deepcopy(EVENTS)

class Handler(SimpleHTTPRequestHandler):
 def __init__(self,*args,**kwargs):
  super().__init__(*args,directory=str(DIST),**kwargs)
 def log_message(self,format,*args):
  with (BASE/'http.log').open('a') as log: log.write((format%args)+'\n')
 def record(self):
  with (BASE/'requests.jsonl').open('a') as log: log.write(json.dumps({'at':time.time(),'method':self.command,'path':self.path})+'\n')
 def respond(self,value,status=200):
  payload=json.dumps(value,ensure_ascii=False).encode()
  self.send_response(status);self.send_header('Content-Type','application/json; charset=utf-8');self.send_header('Cache-Control','no-store');self.send_header('Content-Length',str(len(payload)));self.end_headers();self.wfile.write(payload)
 def user(self):
  return {'id':7 if SCENARIO!='user' else 8,'username':'qa-root' if SCENARIO!='user' else 'qa-user','display_name':'QA Synthetic Account','role':100 if SCENARIO!='user' else 1,'status':1,'quota':250000000,'used_quota':123456,'request_count':1000,'group':'default','email':'qa@example.invalid','language':'zh-CN','setting':'{}','permissions':{}}
 def auth(self):
  now=int(time.time())
  return {'access_token':'synthetic-ui-qa-token','token_type':'Bearer','access_expires_at':now+86400,'user':self.user(),'session':{'sid':'qa-isolated-session-'+SCENARIO,'current':True,'login_method':'qa-synthetic','ip':'127.0.0.1','user_agent':'QA browser','created_at':now,'last_active_at':now,'expires_at':now+86400}}
 def do_GET(self):
  global SCENARIO,rows
  parsed=urlsplit(self.path);path=parsed.path
  if path.startswith('/api/') or path.startswith('/__qa/'):self.record()
  scenario=parse_qs(parsed.query).get('qa_scenario',[None])[0]
  if scenario in ['normal','queue_unavailable','status_error','empty','user'] and scenario!=SCENARIO:
   with LOCK: SCENARIO=scenario;rows=[] if scenario=='empty' else copy.deepcopy(EVENTS)
  if path=='/__qa/state':return self.respond({'scenario':SCENARIO,'counters':COUNTERS,'remaining_events':len(rows)})
  if path=='/api/setup':return self.respond({'success':True,'data':{'status':True,'root_init':True,'database_type':'postgres'}})
  if path=='/api/status':return self.respond({'success':True,'data':{'system_name':'Billing UI QA','version':'qa-synthetic','logo':'/logo.png','setup':True,'display_in_currency':True,'quota_display_type':'USD','quota_per_unit':500000,'usd_exchange_rate':1,'PasswordLoginEnabled':True,'PasswordRegisterEnabled':False,'demo_site_enabled':False,'docs_link':'','Footer':'','top_up_link':''}})
  if path=='/api/billing/speed/status':
   COUNTERS['status_reads']+=1
   if SCENARIO=='status_error':return self.respond({'success':False,'message':'synthetic status outage'})
   status=copy.deepcopy(STATUS);status['sampled_at']=int(time.time());status['queue']['sampled_at']=int(time.time());status['queue']['dead_letters']=len(rows)
   if SCENARIO=='queue_unavailable':status['queue'].update({'available':False,'stream_length':None,'pending':None,'dead_letters':None,'error':'redis_queue_unavailable'})
   return self.respond({'success':True,'data':status})
  if path=='/api/billing/speed/dead-letters':return self.respond({'success':True,'data':rows})
  if path=='/api/option/model_pricing/issues':return self.respond({'success':True,'data':[]})
  if path=='/api/user/self':return self.respond({'success':True,'data':self.user()})
  if path in ['/api/notice','/api/about']:return self.respond({'success':True,'data':''})
  if path.startswith('/api/'):
   return self.respond({'success':True,'data':{'items':[],'total':0,'unread_count':0}})
  target=(DIST/path.lstrip('/')).resolve()
  if not target.is_relative_to(DIST.resolve()):return self.send_error(403)
  if not target.is_file():self.path='/index.html'
  return super().do_GET()
 def do_POST(self):
  global rows
  self.record();path=urlsplit(self.path).path
  length=int(self.headers.get('Content-Length','0'))
  if length:self.rfile.read(length)
  if path in ['/api/user/auth/refresh','/api/user/login']:return self.respond({'success':True,'data':self.auth()})
  if path.startswith('/api/billing/speed/dead-letters/') and path.endswith('/replay'):
   event_id=path.split('/')[-2]
   COUNTERS['replay_requests']+=1
   time.sleep(1.2)
   with LOCK:
    if not any(row['id']==event_id for row in rows):return self.respond({'success':False,'message':'speed billing dead letter not found'})
    rows=[row for row in rows if row['id']!=event_id]
   return self.respond({'success':True,'message':'event queued for replay'})
  return self.respond({'success':True})

print('Synthetic UI QA server: http://127.0.0.1:44173',flush=True)
ThreadingHTTPServer(('127.0.0.1',44173),Handler).serve_forever()
