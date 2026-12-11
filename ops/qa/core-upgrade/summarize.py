#!/usr/bin/env python3
import collections,hashlib,json,math,pathlib,sys

def artifact_manifest(evidence):
    files = {}
    for role in ("mock", "load"):
        name = role + "-runtime-startup.json"
        digest, status = None, "unavailable"
        try:
            raw = (evidence / name).read_bytes()
            digest = hashlib.sha256(raw).hexdigest()
            record = json.loads(raw)
            if (type(record) is dict and record.get("schema") == "coreqa-runtime-startup-v1"
                    and record.get("role") == role):
                status = "schema_role_match_only"
        except (OSError, UnicodeError, ValueError):
            pass
        files[role] = {"name": name, "sha256": digest, "receipt_status": status}
    return {"schema": "coreqa-runtime-artifacts-v1",
            "scope": "file_hashes_only_not_environment_equivalence", "files": files}


def summarize_pg_samples(rows):
    """Only paired complete PostgreSQL observations contribute to either max.

    A missing, errored or incomplete PG subrecord is not a zero observation.
    These sampled maxima are descriptive, not load or accounting gates.
    """
    valid = failed = 0
    max_blocked = max_connections = None
    for row in rows:
        sample = row.get("pg") if type(row) is dict else None
        db = sample.get("db") if type(sample) is dict else None
        blocked = sample.get("blocked") if type(sample) is dict else None
        connections = db.get("numbackends") if type(db) is dict else None
        if (type(sample) is not dict or "query_error" in sample or
                type(blocked) is not int or blocked < 0 or
                type(connections) is not int or connections < 0):
            failed += 1
            continue
        valid += 1
        max_blocked = blocked if max_blocked is None else max(max_blocked, blocked)
        max_connections = connections if max_connections is None else max(max_connections, connections)
    return {"max_pg_blocked_sample": max_blocked, "max_pg_connections": max_connections,
            "pg_valid_samples": valid, "pg_failed_samples": failed}


if __name__ == "__main__":
    p=pathlib.Path(sys.argv[1])
    def read(name):return [json.loads(x) for x in (p/name).read_text().splitlines() if x]
    def quantiles(v):
     v=sorted(v);return {str(q):v[max(0,math.ceil(q*len(v))-1)] if v else None for q in [.5,.95,.99]}
    c=read('client.jsonl');u={x['fixture_id']:x for x in read('upstream.jsonl')};r=read('resources.jsonl');a=json.loads((p/'client.summary.json').read_text())
    o={'source_commit':(p/'source-commit.txt').read_text().strip(),'binary_source_commit':(p/'binary-source-commit.txt').read_text().strip(),'arrivals':a,'groups':{}}
    o['runtime_startup_artifacts']=artifact_manifest(p)
    provenance=json.loads((p/'preflight.json').read_text())
    o['run_kind']='upgrade' if 'QA_BOOTSTRAP' in provenance['binaries'] else 'fresh-seeded'
    for label,rows in [('all',c),('hot',[x for x in c if x['account']=='hot']),('control',[x for x in c if x['account']=='control']),('long',[x for x in c if x['stream']]),('short',[x for x in c if not x['stream']])]:
     s=[x for x in rows if x['outcome']=='success'];o['groups'][label]={'planned':len(rows),'outcomes':dict(collections.Counter(x['outcome'] for x in rows)),'first_ms':quantiles([x['first_ms'] for x in s if x.get('first_ms') is not None]),'terminal_ms':quantiles([x['duration_ms'] for x in s]),'non_upstream_first_ms':quantiles([x['first_ms']-u[x['fixture_id']]['first_ms'] for x in s if x.get('first_ms') is not None and x['fixture_id'] in u]),'completion_rpm_during_arrival_window':sum(1 for x in s if x['started_ms']+x['duration_ms']<=a['plateau_seconds']*1000)*60/a['plateau_seconds']}
    o['resources']={'samples':len(r),'max_mock_active':max((x.get('upstream',{}).get('active',0) for x in r),default=0),'max_mock_peak':max((x.get('upstream',{}).get('peak',0) for x in r),default=0),'min_memory_available_kb':min((x['memory_kb']['MemAvailable'] for x in r),default=0),**summarize_pg_samples(r)}
    o['reconciliation']=json.loads((p/'reconciliation.json').read_text());(p/'result.json').write_text(json.dumps(o,indent=2));print(json.dumps(o,indent=2))
