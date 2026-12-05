#!/usr/bin/env python3
"""Reconstructed loopback-only open-loop driver; never retries/replays requests."""
import argparse, asyncio, collections, json, math, pathlib, time, uuid
from aiohttp import ClientSession, ClientTimeout, TCPConnector, web
from gates import schedule_counts

def emit(f, row):
    f.write(json.dumps(row, separators=(',', ':'))+'\n');f.flush()
def pct(values, q):
    values=sorted(values)
    return values[max(0, math.ceil(len(values)*q)-1)] if values else None

async def mock(args):
    out=open(args.output,'a',buffering=1);active=0;peak=0
    async def call(req):
        nonlocal active,peak
        data=await req.json();marker=data['messages'][0]['content'];t=time.perf_counter()
        if not marker.startswith('coreqa:'):raise web.HTTPForbidden()
        active+=1;peak=max(peak,active)
        row={'fixture_id':marker,'start_wall':time.time(),'active':active,'peak':peak,'input':128,'output':16,'model':data.get('model')}
        try:
            await asyncio.sleep(args.delay_ms/1000)
            if not data.get('stream'):
                row.update(first_ms=(time.perf_counter()-t)*1000,terminal=True)
                return web.json_response({'id':marker,'object':'chat.completion','created':1,'model':'gpt-4o-mini','choices':[{'index':0,'message':{'role':'assistant','content':'synthetic completion'},'finish_reason':'stop'}],'usage':{'prompt_tokens':128,'completion_tokens':16,'total_tokens':144}})
            res=web.StreamResponse(headers={'Content-Type':'text/event-stream','Cache-Control':'no-cache'});await res.prepare(req)
            common={'id':marker,'object':'chat.completion.chunk','created':1,'model':'gpt-4o-mini'}
            async def chunk(payload):await res.write(('data: '+json.dumps(payload)+'\n\n').encode())
            await chunk({**common,'choices':[{'index':0,'delta':{'content':'synthetic '},'finish_reason':None}]})
            row['first_ms']=(time.perf_counter()-t)*1000
            finish=t+(args.stream_seconds if ':long:' in marker else 0)
            while time.perf_counter()<finish:
                await asyncio.sleep(min(1,finish-time.perf_counter()))
                await chunk({**common,'choices':[{'index':0,'delta':{'content':'.'},'finish_reason':None}]})
            await chunk({**common,'choices':[{'index':0,'delta':{},'finish_reason':'stop'}],'usage':{'prompt_tokens':128,'completion_tokens':16,'total_tokens':144}})
            await res.write(b'data: [DONE]\n\n');await res.write_eof();row['terminal']=True
            return res
        except (ConnectionResetError,asyncio.CancelledError):
            row.update(terminal=False,error='client_disconnected');raise
        finally:
            active-=1;row['duration_ms']=(time.perf_counter()-t)*1000;emit(out,row)
    async def state(req):return web.json_response({'active':active,'peak':peak})
    app=web.Application();app.router.add_post('/v1/chat/completions',call);app.router.add_get('/state',state)
    runner=web.AppRunner(app);await runner.setup();await web.TCPSite(runner,'127.0.0.1',56564).start();await asyncio.Event().wait()

async def load(args):
    fixture=json.load(open(args.fixture));assert fixture.get('synthetic_only') and fixture['base_url']=='http://127.0.0.1:56563'
    counts=schedule_counts({'rpm':args.rpm,'control_rpm':args.control_rpm,'plateau_seconds':args.seconds})
    output=pathlib.Path(args.output);out=open(output,'w',buffering=1)
    run=uuid.uuid4().hex[:12];active=0;peak=0;rows=[];tasks=set();started=time.perf_counter();interrupted=False
    stop_file=pathlib.Path(args.stop_file) if args.stop_file else None
    async with ClientSession(timeout=ClientTimeout(total=args.stream_seconds+60),connector=TCPConnector(limit=0,limit_per_host=0)) as client:
        async def request(n,who,due):
            nonlocal active,peak
            lag=(time.perf_counter()-due)*1000;long=who=='hot' and n%args.long_every==0
            fid=f'coreqa:{run}:{who}:{"long" if long else "short"}:{n}'
            row={'fixture_id':fid,'account':who,'attempt':1,'scheduled_ms':(due-started)*1000,'schedule_lag_ms':lag,'stream':long}
            if lag>args.max_schedule_lag_ms or active>=args.max_inflight:
                row.update(outcome='generator_unsent',active=active);emit(out,row);rows.append(row);return
            active+=1;peak=max(peak,active);t=time.perf_counter();row['started_ms']=(t-started)*1000
            payload={'model':'gpt-4o-mini','messages':[{'role':'user','content':fid}],'max_tokens':16,'stream':long}
            if long:payload['stream_options']={'include_usage':True}
            try:
                async with client.post(fixture['base_url']+'/v1/chat/completions',json=payload,headers={'Authorization':'Bearer '+fixture['keys'][who]['key']}) as res:
                    row.update(status=res.status,request_id=res.headers.get('X-Oneapi-Request-Id'),headers_ms=(time.perf_counter()-t)*1000)
                    body=b'';first=None
                    async for chunk in res.content.iter_any():
                        body+=chunk
                        if first is None and b'content' in body:first=(time.perf_counter()-t)*1000
                    row['first_ms']=first;row['terminal']=b'[DONE]' in body if long else b'finish_reason' in body
                    row['outcome']='success' if res.status==200 and row['terminal'] else 'gateway_reject' if res.status!=200 else 'stream_failure'
                    if res.status!=200:
                        try:
                            e=json.loads(body).get('error',{});row.update(error_code=e.get('code'),error_type=e.get('type'),error_message=str(e.get('message',''))[:300])
                        except (ValueError,AttributeError):row['error_code']='unparsed'
            except Exception as e:row.update(outcome='client_error',error_code=type(e).__name__)
            finally:
                row['duration_ms']=(time.perf_counter()-t)*1000;active-=1;emit(out,row);rows.append(row)
        async def schedule(who,rpm):
            nonlocal interrupted
            for n in range(counts[who]):
                due=started+n*60/rpm;await asyncio.sleep(max(0,due-time.perf_counter()))
                if stop_file and stop_file.exists():interrupted=True;break
                task=asyncio.create_task(request(n,who,due));tasks.add(task);task.add_done_callback(tasks.discard)
        await asyncio.gather(schedule('hot',args.rpm),schedule('control',args.control_rpm))
        if not interrupted:await asyncio.sleep(max(0,started+args.seconds-time.perf_counter()))
        arrival_end=time.perf_counter();inflight=active
        while tasks:await asyncio.gather(*list(tasks))
    good=[r for r in rows if r['outcome']=='success'];first=[r['first_ms'] for r in good if r.get('first_ms') is not None]
    summary={'run':run,'rpm':args.rpm,'control_rpm':args.control_rpm,'plateau_seconds':args.seconds,'stream_seconds':args.stream_seconds,'long_every':args.long_every,'planned':sum(counts.values()),'outcomes':dict(collections.Counter(r['outcome'] for r in rows)),'retry_count':0,'peak_client_active':peak,'active_at_plateau_end':inflight,'drain_seconds':time.perf_counter()-arrival_end,'first_ms':{str(q):pct(first,q) for q in [.5,.95,.99]},'rejections':dict(collections.Counter(str(r.get('error_code')) for r in rows if r['outcome']=='gateway_reject'))}
    summary.update(interrupted=interrupted,arrival_seconds=arrival_end-started,unissued_after_stop=summary['planned']-len(rows),max_inflight=args.max_inflight,max_schedule_lag_ms=args.max_schedule_lag_ms)
    output.with_suffix('.summary.json').write_text(json.dumps(summary,indent=2));print(json.dumps(summary))

if __name__=='__main__':
    p=argparse.ArgumentParser();p.add_argument('mode',choices=['mock','load']);p.add_argument('--output',required=True);p.add_argument('--fixture');p.add_argument('--stop-file')
    for name,default in [('rpm',3000),('control-rpm',60),('seconds',1800),('stream-seconds',120),('long-every',10),('delay-ms',20),('max-inflight',2500),('max-schedule-lag-ms',500)]:p.add_argument('--'+name,type=int,default=default)
    args=p.parse_args();asyncio.run(mock(args) if args.mode=='mock' else load(args))
