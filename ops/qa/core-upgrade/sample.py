#!/usr/bin/env python3
import json,pathlib,subprocess,sys,time,urllib.request
out=open(sys.argv[1],'w',buffering=1);pids=[int(x) for x in sys.argv[2:]]
query="""SELECT json_build_object('activity',(SELECT json_agg(x) FROM (SELECT state,wait_event_type,wait_event,count(*) FROM pg_stat_activity WHERE datname='coreupgrade' AND pid<>pg_backend_pid() GROUP BY 1,2,3)x),'blocked',(SELECT count(*) FROM pg_stat_activity WHERE cardinality(pg_blocking_pids(pid))>0),'db',(SELECT row_to_json(x) FROM (SELECT numbackends,xact_commit,xact_rollback,deadlocks,temp_bytes,blks_read,blks_hit FROM pg_stat_database WHERE datname='coreupgrade')x),'receipts',(SELECT json_agg(x) FROM (SELECT state,count(*) FROM billing_finalizations GROUP BY state)x))"""
while True:
 row={'time':time.time(),'processes':{}}
 for pid in pids:
  try:
   s=pathlib.Path(f'/proc/{pid}/stat').read_text().split();row['processes'][pid]={'cpu_user_ticks':int(s[13]),'cpu_system_ticks':int(s[14]),'rss_pages':int(s[23]),'threads':int(s[19]),'fd':len(list(pathlib.Path(f'/proc/{pid}/fd').iterdir()))}
  except (FileNotFoundError,ProcessLookupError):row['processes'][pid]={'exited':True}
 try:
  r=subprocess.run(['psql','postgres://qa@127.0.0.1:56561/coreupgrade?sslmode=disable','-XAt','-c',query],capture_output=True,text=True,timeout=3);row['pg']=json.loads(r.stdout) if r.returncode==0 else {'query_error':r.returncode}
 except (subprocess.TimeoutExpired,json.JSONDecodeError):row['pg']={'query_error':'timeout_or_invalid_json'}
 try:row['upstream']=json.load(urllib.request.urlopen('http://127.0.0.1:56564/state',timeout=2))
 except Exception:row['upstream']={'error':'state_unavailable'}
 row['loadavg']=pathlib.Path('/proc/loadavg').read_text().strip();row['memory_kb']={l.split(':')[0]:int(l.split()[1]) for l in pathlib.Path('/proc/meminfo').read_text().splitlines() if l.startswith(('MemTotal:','MemAvailable:','SwapFree:'))}
 out.write(json.dumps(row,separators=(',',':'))+'\n');time.sleep(2)
