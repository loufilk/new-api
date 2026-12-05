#!/usr/bin/env python3
import collections,json,math,pathlib,sys
p=pathlib.Path(sys.argv[1])
def read(name):return [json.loads(x) for x in (p/name).read_text().splitlines() if x]
def quantiles(v):
 v=sorted(v);return {str(q):v[max(0,math.ceil(q*len(v))-1)] if v else None for q in [.5,.95,.99]}
c=read('client.jsonl');u={x['fixture_id']:x for x in read('upstream.jsonl')};r=read('resources.jsonl');a=json.loads((p/'client.summary.json').read_text())
o={'source_commit':(p/'source-commit.txt').read_text().strip(),'binary_source_commit':(p/'binary-source-commit.txt').read_text().strip(),'arrivals':a,'groups':{}}
provenance=json.loads((p/'preflight.json').read_text())
o['run_kind']='upgrade' if 'QA_BOOTSTRAP' in provenance['binaries'] else 'fresh-seeded'
for label,rows in [('all',c),('hot',[x for x in c if x['account']=='hot']),('control',[x for x in c if x['account']=='control']),('long',[x for x in c if x['stream']]),('short',[x for x in c if not x['stream']])]:
 s=[x for x in rows if x['outcome']=='success'];o['groups'][label]={'planned':len(rows),'outcomes':dict(collections.Counter(x['outcome'] for x in rows)),'first_ms':quantiles([x['first_ms'] for x in s if x.get('first_ms') is not None]),'terminal_ms':quantiles([x['duration_ms'] for x in s]),'non_upstream_first_ms':quantiles([x['first_ms']-u[x['fixture_id']]['first_ms'] for x in s if x.get('first_ms') is not None and x['fixture_id'] in u]),'completion_rpm_during_arrival_window':sum(1 for x in s if x['started_ms']+x['duration_ms']<=a['plateau_seconds']*1000)*60/a['plateau_seconds']}
o['resources']={'samples':len(r),'max_mock_active':max((x.get('upstream',{}).get('active',0) for x in r),default=0),'max_mock_peak':max((x.get('upstream',{}).get('peak',0) for x in r),default=0),'max_pg_blocked_sample':max((x.get('pg',{}).get('blocked',0) for x in r),default=0),'max_pg_connections':max((x.get('pg',{}).get('db',{}).get('numbackends',0) for x in r),default=0),'min_memory_available_kb':min((x['memory_kb']['MemAvailable'] for x in r),default=0)}
o['reconciliation']=json.loads((p/'reconciliation.json').read_text());(p/'result.json').write_text(json.dumps(o,indent=2));print(json.dumps(o,indent=2))
