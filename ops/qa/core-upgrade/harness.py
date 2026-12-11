#!/usr/bin/env python3
"""Reconstructed loopback-only open-loop driver; never retries/replays requests."""
import argparse, asyncio, collections, hashlib, json, math, os, pathlib, re, stat, sys, time, uuid
import aiohttp
from aiohttp import ClientSession, ClientTimeout, TCPConnector, web
from gates import (CHAT_ENDPOINT, CONTROL_ONLY_LOAD_PROFILE, RETRY_COUNT_SCOPE,
                   STANDARD_LOAD_PROFILE, schedule_counts)
from load_clock import publish_load_clock

def file_digest(path):
    try:
        with open(path, "rb") as stream:
            before = os.fstat(stream.fileno())
            if not stat.S_ISREG(before.st_mode):
                return None
            digest = hashlib.sha256()
            for chunk in iter(lambda: stream.read(1024 * 1024), b""):
                digest.update(chunk)
            after = os.fstat(stream.fileno())
        fields = ("st_dev", "st_ino", "st_size", "st_mtime_ns", "st_ctime_ns")
        return digest.hexdigest() if all(getattr(before, key) == getattr(after, key) for key in fields) else None
    except (OSError, TypeError, ValueError):
        return None


def write_receipt(role, aiohttp):
    try:
        affinity = sorted(os.sched_getaffinity(0))
        if not affinity or any(type(cpu) is not int or cpu < 0 for cpu in affinity):
            affinity = None
    except (AttributeError, OSError, TypeError):
        affinity = None
    version = getattr(aiohttp, "__version__", None)
    if not isinstance(version, str) or not re.fullmatch(r"[0-9][0-9A-Za-z.!+_-]*", version):
        version = None
    receipt = {
        "schema": "coreqa-runtime-startup-v1", "role": role, "pid": os.getpid(),
        "scope": "startup_backing_files_not_loaded_memory_or_environment_equivalence",
        "python_version": list(sys.version_info),
        "python_executable_sha256": file_digest("/proc/self/exe"),
        "aiohttp_version": version,
        "aiohttp_entry_file_sha256": file_digest(getattr(aiohttp, "__file__", None)),
        "sched_affinity_cpus": affinity,
        "cpu_quota": None, "host_identity": None, "dependency_graph": None,
    }
    # Only run.sh chooses the file: no path option or ambient output variable.
    with os.fdopen(3, "w", encoding="utf-8") as output:
        json.dump(receipt, output, sort_keys=True)
        output.write("\n")
        output.flush()


def emit(f, row):
    f.write(json.dumps(row, separators=(',', ':'))+'\n');f.flush()
def pct(values, q):
    values=sorted(values)
    return values[max(0, math.ceil(len(values)*q)-1)] if values else None

UPSTREAM_ATTEMPT = re.compile(r'chatcmpl-coreqa-[0-9a-f]{32}')

def strict_json(raw):
    def unique(pairs):
        value = {}
        for key, item in pairs:
            if key in value:
                raise ValueError('duplicate JSON member')
            value[key] = item
        return value
    return json.loads(raw, object_pairs_hook=unique)

def observe_chat_frame(row, frame, start, field, numbered_chunks=0):
    if not isinstance(frame, dict) or frame.get('error') is not None:
        raise ValueError('invalid or error Chat frame')
    attempt = frame.get('id')
    if not isinstance(attempt, str) or not UPSTREAM_ATTEMPT.fullmatch(attempt):
        raise ValueError('missing original upstream attempt')
    if row.setdefault('upstream_attempt_id', attempt) != attempt:
        raise ValueError('upstream attempt switched within one response')
    choices = frame.get('choices')
    if not isinstance(choices, list):
        raise ValueError('invalid Chat choices')
    finished = False
    for choice in choices:
        if not isinstance(choice, dict):
            raise ValueError('invalid Chat choice')
        message = choice.get(field, {})
        content = message.get('content') if isinstance(message, dict) else None
        if isinstance(content, str) and content and row.get('first_ms') is None:
            row['first_ms'] = (time.perf_counter()-start)*1000
        if numbered_chunks and content:
            index = row.get('content_frames', 0)
            expected = 'synthetic ' if index == 0 else f' [{index-1:03}]'
            if index > numbered_chunks or content != expected:
                raise ValueError('unexpected numbered content frame')
            row['content_frames'] = index + 1
        finished |= choice.get('finish_reason') == 'stop'
    return finished

async def read_chat_stream(res, row, start, numbered_chunks=0):
    data, size, finished, done, is_error = [], 0, False, False, False
    async for wire in res.content:
        line = wire.rstrip(b'\r\n')
        if not line:
            if is_error:
                raise ValueError('stream sent an explicit error event')
            if data:
                payload = b'\n'.join(data)
                if done:
                    raise ValueError('unexpected data after terminal event')
                if payload == b'[DONE]':
                    done = True
                else:
                    finished |= observe_chat_frame(row, strict_json(payload), start, 'delta', numbered_chunks)
            data, size, is_error = [], 0, False
        elif line.startswith(b'data:'):
            part = line[5:].removeprefix(b' ')
            size += len(part) + 1
            if size > 65536:
                raise ValueError('oversized synthetic SSE event')
            data.append(part)
        elif line.startswith(b'event:'):
            is_error |= line[6:].strip() == b'error'
    if numbered_chunks and row.get('content_frames') != numbered_chunks + 1:
        return False
    return done and not data and not is_error and finished and row.get('first_ms') is not None

async def read_bounded_body(res, limit):
    body = bytearray()
    async for chunk in res.content.iter_chunked(4096):
        if len(body)+len(chunk) > limit:
            raise ValueError('oversized synthetic HTTP body')
        body.extend(chunk)
    return body

async def mock(args):
    out=open(args.output,'a',buffering=1);active=0;peak=0;accepted=0;received=0
    async def call(req):
        nonlocal active,peak,accepted,received
        received+=1
        data=await req.json();marker=data['messages'][0]['content'];t=time.perf_counter()
        if not marker.startswith('coreqa:'):raise web.HTTPForbidden()
        active+=1;peak=max(peak,active);accepted+=1
        attempt='chatcmpl-coreqa-'+uuid.uuid4().hex
        row={'fixture_id':marker,'upstream_attempt_id':attempt,'start_counter':t,'start_wall':time.time(),'active':active,'peak':peak,'input':128,'output':16,'model':data.get('model'),'max_tokens':data.get('max_tokens')}
        try:
            await asyncio.sleep(args.delay_ms/1000)
            if not data.get('stream'):
                row.update(first_ms=(time.perf_counter()-t)*1000,terminal=True)
                return web.json_response({'id':attempt,'object':'chat.completion','created':1,'model':'gpt-4o-mini','choices':[{'index':0,'message':{'role':'assistant','content':'synthetic completion'},'finish_reason':'stop'}],'usage':{'prompt_tokens':128,'completion_tokens':16,'total_tokens':144}},headers={'X-Oneapi-Request-Id':attempt})
            res=web.StreamResponse(headers={'Content-Type':'text/event-stream','Cache-Control':'no-cache','X-Oneapi-Request-Id':attempt});await res.prepare(req)
            common={'id':attempt,'object':'chat.completion.chunk','created':1,'model':'gpt-4o-mini'}
            async def chunk(payload):await res.write(('data: '+json.dumps(payload)+'\n\n').encode())
            await chunk({**common,'choices':[{'index':0,'delta':{'content':'synthetic '},'finish_reason':None}]})
            row['first_ms']=(time.perf_counter()-t)*1000
            if args.numbered_chunks:
                for index in range(args.numbered_chunks):
                    await chunk({**common,'choices':[{'index':0,'delta':{'content':f' [{index:03}]'},'finish_reason':None}]})
            else:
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
    async def state(req):return web.json_response({'kind':'coreqa-mock-v1','pid':os.getpid(),'active':active,'peak':peak,'accepted':accepted,'received':received})
    app=web.Application();app.router.add_post(CHAT_ENDPOINT,call);app.router.add_get('/state',state)
    runner=web.AppRunner(app);await runner.setup();await web.TCPSite(runner,'127.0.0.1',56564).start();await asyncio.Event().wait()

async def load(args):
    fixture=json.load(open(args.fixture))
    if fixture.get('synthetic_only') is not True or fixture.get('base_url')!='http://127.0.0.1:56563':
        raise ValueError('load requires the exact disposable loopback fixture')
    counts=schedule_counts({'load_profile':args.load_profile,'rpm':args.rpm,
                            'control_rpm':args.control_rpm,'plateau_seconds':args.seconds})
    output=pathlib.Path(args.output);out=open(output,'w',buffering=1)
    run=uuid.uuid4().hex[:12];active=0;peak=0;rows=[];tasks=set();interrupted=False
    stop_file=pathlib.Path(args.stop_file) if args.stop_file else None
    async with ClientSession(timeout=ClientTimeout(total=args.stream_seconds+60),connector=TCPConnector(limit=0,limit_per_host=0),trust_env=False) as client:
        clock = publish_load_clock(args.load_clock or output.with_name('load-clock.json'), run, args.seconds)
        started = clock['started_counter']
        async def request(n,who,due):
            nonlocal active,peak
            lag=(time.perf_counter()-due)*1000;long=who=='hot' and n%args.long_every==0
            fid=f'coreqa:{run}:{who}:{"long" if long else "short"}:{n}'
            row={'fixture_id':fid,'account':who,'attempt':1,'scheduled_ms':(due-started)*1000,'schedule_lag_ms':lag,'stream':long}
            if lag>args.max_schedule_lag_ms or active>=args.max_inflight:
                row.update(outcome='generator_unsent',active=active);emit(out,row);rows.append(row);return
            active+=1;peak=max(peak,active);t=time.perf_counter();row.update(started_ms=(t-started)*1000,started_counter=t,started_wall=time.time())
            payload={'model':'gpt-4o-mini','messages':[{'role':'user','content':fid}],'max_tokens':args.max_output_tokens,'stream':long}
            if long:payload['stream_options']={'include_usage':True}
            try:
                async with client.post(fixture['base_url']+CHAT_ENDPOINT,json=payload,headers={'Authorization':'Bearer '+fixture['keys'][who]['key']},allow_redirects=False) as res:
                    gateway_ids=res.headers.getall('X-Oneapi-Request-Id',[])
                    row.update(status=res.status,request_id=gateway_ids[0] if len(gateway_ids)==1 else None,headers_ms=(time.perf_counter()-t)*1000)
                    if res.status!=200:
                        row.update(outcome='gateway_reject',terminal=False)
                        if 300<=res.status<400:
                            row['error_code']='redirect_blocked'
                            return
                        try:
                            e=json.loads(await read_bounded_body(res,65536)).get('error',{});row.update(error_code=e.get('code'),error_type=e.get('type'),error_message=str(e.get('message',''))[:300])
                        except (ValueError,AttributeError):row['error_code']='unparsed'
                    else:
                        try:
                            if long:
                                row['terminal']=await read_chat_stream(res,row,t,args.numbered_chunks)
                            else:
                                frame=strict_json(await read_bounded_body(res,65536))
                                row['terminal']=observe_chat_frame(row,frame,t,'message') and row.get('first_ms') is not None
                            row['outcome']='success' if row['terminal'] else 'stream_failure'
                            if row['outcome']=='success' and not row['request_id']:
                                row.update(outcome='stream_failure',terminal=False,error_code='missing_or_duplicate_gateway_id')
                        except (ValueError,TypeError):
                            row.update(outcome='stream_failure',terminal=False,error_code='invalid_chat_terminal_or_identity')
            except Exception as e:row.update(outcome='client_error',terminal=False,error_code=type(e).__name__)
            finally:
                row['duration_ms']=(time.perf_counter()-t)*1000;active-=1;emit(out,row);rows.append(row)
        async def schedule(who,rpm):
            nonlocal interrupted
            if not counts[who]:
                return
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
    summary.update(load_profile=args.load_profile,endpoint=CHAT_ENDPOINT,planned_by_account=counts,
                   retry_count_scope=RETRY_COUNT_SCOPE,transport_retries=None,settlement_replays=None)
    summary.update(interrupted=interrupted,arrival_seconds=arrival_end-started,unissued_after_stop=summary['planned']-len(rows),max_inflight=args.max_inflight,max_schedule_lag_ms=args.max_schedule_lag_ms,max_output_tokens=args.max_output_tokens,active_after_drain=active,load_clock=clock)
    output.with_suffix('.summary.json').write_text(json.dumps(summary,indent=2));print(json.dumps(summary))

if __name__=='__main__':
    p=argparse.ArgumentParser();p.add_argument('mode',choices=['mock','load']);p.add_argument('--output',required=True);p.add_argument('--fixture');p.add_argument('--stop-file');p.add_argument('--load-clock')
    for name,default in [('rpm',3000),('control-rpm',60),('seconds',1800),('stream-seconds',120),('long-every',10),('delay-ms',20),('max-inflight',2500),('max-schedule-lag-ms',500),('max-output-tokens',16)]:p.add_argument('--'+name,type=int,default=default)
    p.add_argument('--load-profile', choices=[STANDARD_LOAD_PROFILE, CONTROL_ONLY_LOAD_PROFILE],
                   default=STANDARD_LOAD_PROFILE)
    p.add_argument('--numbered-chunks', type=int, default=0,
                   help='emit and verify this many numbered content frames instead of holding streams open')
    p.add_argument('--record-runtime-startup', action='store_true',
                   help='write startup observations to runner-owned descriptor 3 before networking')
    args=p.parse_args()
    if not 0 <= args.numbered_chunks <= 1024:
        p.error('numbered chunk count must be between 0 and 1024')
    if not 0<=args.stream_seconds<=3600 or args.long_every<1 or args.max_inflight<1 or args.max_schedule_lag_ms<1 or not 0<=args.delay_ms<=10000 or not 0<args.seconds<=14400 or not 16<=args.max_output_tokens<=1048576:
        p.error('invalid timing or capacity for isolated driver')
    if args.record_runtime_startup:
        try:
            write_receipt(args.mode, aiohttp)
        except (OSError, ValueError):
            p.error('runtime startup receipt unavailable')
    asyncio.run(mock(args) if args.mode=='mock' else load(args))
