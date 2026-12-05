#!/usr/bin/env python3
"""Offline per-ID financial reconciliation. Incomplete evidence fails closed."""
import collections,json,math,pathlib,sys
from price_oracle import load_contract, expected_quota

def reconcile(directory):
    p=pathlib.Path(directory)
    def read(name):return [json.loads(s) for s in (p/name).read_text().splitlines() if s]
    def group(rows,key):
        d=collections.defaultdict(list)
        for r in rows:d[r.get(key)].append(r)
        return d
    clients=read('client.jsonl');upstream=read('upstream.jsonl');receipts=read('receipts.jsonl');ledger=read('ledger.jsonl');usage=read('usage.jsonl')
    ups=group(upstream,'fixture_id');rs=group(receipts,'request_id');ls=group(ledger,'request_id');logs=group(usage,'request_id')
    errors=[];unresolved=[];extra=[];checked=0
    contract=None
    try:contract=load_contract(p)
    except (OSError,KeyError,TypeError,ValueError) as exc:errors.append({'reason':'invalid_pricing_contract','detail':str(exc)})
    for c in clients:
        rid=c.get('request_id');u=ups[c['fixture_id']];r=rs[rid];l=ls[rid];log=[x for x in logs[rid] if x['type']==2]
        def err(why):errors.append({'fixture_id':c['fixture_id'],'request_id':rid,'reason':why})
        if len(u)>1:err('duplicate_upstream_dispatch')
        if len(r)>1:err('duplicate_billing_receipt')
        if c['outcome']=='success':
            checked+=1
            if len(u)!=1 or not u[0].get('terminal'):err('missing_upstream_terminal')
            if len(r)!=1 or r[0]['state']!='settled':err('missing_settled_receipt');continue
            uid,tid=(5301,5401) if c['account']=='hot' else (5302,5402)
            if r[0]['user_id']!=uid or r[0]['token_id']!=tid:err('original_account_or_key_mismatch')
            if any(x['user_id']!=uid for x in l+log):err('cross_account_evidence')
            actual=r[0]['actual_quota']
            if contract is not None and len(u)==1 and len(log)==1:
                try:
                    expected=expected_quota(contract,u[0],log[0])
                    if actual!=expected or log[0]['quota']!=expected or sum(x['delta'] for x in l)!=-expected:err('charge_differs_from_independent_price_oracle')
                except (KeyError,TypeError,ValueError,ArithmeticError):err('unverifiable_settled_price_snapshot')
            if sum(x['delta'] for x in l)!=-actual:err('ledger_net_differs_from_receipt')
            if len(log)!=1 or log[0]['quota']!=actual:err('usage_log_missing_duplicate_or_wrong_amount')
            elif log[0]['prompt_tokens']!=128 or log[0]['completion_tokens']!=16:err('authoritative_usage_mismatch')
            if c.get('first_ms') is not None and len(u)==1:extra.append(c['first_ms']-u[0]['first_ms'])
        else:
            if not u and (sum(x['delta'] for x in l)!=0 or log):err('undispatched_request_debited')
            if u:unresolved.append({'fixture_id':c['fixture_id'],'request_id':rid,'outcome':c['outcome'],'state':[x['state'] for x in r]})
    ids=[c['request_id'] for c in clients if c.get('request_id')];seen=set(ids);fixtures={c['fixture_id'] for c in clients}
    if len(ids)!=len(seen):errors.append({'reason':'duplicate_gateway_request_id'})
    if len(fixtures)!=len(clients):errors.append({'reason':'duplicate_client_fixture'})
    for label,rows in [('receipt',receipts),('ledger',ledger),('usage',usage)]:
        for row in rows:
            if row.get('request_id') not in seen:errors.append({'request_id':row.get('request_id'),'reason':label+'_without_client_record'})
    for row in upstream:
        if row['fixture_id'] not in fixtures:errors.append({'fixture_id':row['fixture_id'],'reason':'upstream_without_client_record'})
    def balances(name):return {int(v[0]):[int(x) for x in v[1:]] for line in (p/name).read_text().splitlines() if (v:=line.split('|'))}
    before=balances('balances-before.csv');after=balances('balances-after.csv')
    for uid,b in before.items():
        a=after[uid];net=sum(x['delta'] for x in ledger if x['user_id']==uid)
        if a[0]-b[0]!=net or a[0]!=sum(a[1:4]):errors.append({'user_id':uid,'reason':'wallet_conservation_failed'})
        for idx,account in enumerate(['paid','bonus','reward'],1):
            if a[idx]-b[idx]!=sum(x['delta'] for x in ledger if x['user_id']==uid and x['account']==account):errors.append({'user_id':uid,'reason':'fund_source_conservation_failed','account':account})
        settled=sum(x['actual_quota'] for x in receipts if x['user_id']==uid and x['state']=='settled')
        if a[4]-b[4]!=settled:errors.append({'user_id':uid,'reason':'user_used_quota_mismatch'})
    tb={x['id']:x for x in read('tokens-before.jsonl')};ta={x['id']:x for x in read('tokens-after.jsonl')}
    for tid,b in tb.items():
        a=ta[tid];settled=sum(x['actual_quota'] for x in receipts if x['token_id']==tid and x['state']=='settled')
        if b['user_id']!=a['user_id'] or b['remain_quota']-a['remain_quota']!=settled or a['used_quota']-b['used_quota']!=settled:errors.append({'token_id':tid,'reason':'token_quota_or_owner_mismatch'})
    for r in receipts:
        if r['state'] not in {'settled','refunded','released'}:unresolved.append({'request_id':r['request_id'],'state':r['state']})
    extra.sort()
    return {'success_checked':checked,'clients':len(clients),'upstream_calls':len(upstream),'receipt_states':dict(collections.Counter(x['state'] for x in receipts)),'mismatch_count':len(errors),'unresolved_count':len(unresolved),'non_upstream_first_ms':{str(q):extra[max(0,math.ceil(q*len(extra))-1)] if extra else None for q in [.5,.95,.99]},'errors':errors,'unresolved':unresolved}

if __name__=='__main__':
    result=reconcile(sys.argv[1]);pathlib.Path(sys.argv[1],'reconciliation.json').write_text(json.dumps(result,indent=2));print(json.dumps(result));sys.exit(1 if result['mismatch_count'] or result['unresolved_count'] else 0)
