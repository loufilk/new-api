import copy,json,pathlib,tempfile,unittest
from reconcile import reconcile
from price_oracle import CONTRACT, OPTIONS
class ReconciliationTest(unittest.TestCase):
 def run_fixture(self,mutate=lambda x:None):
  evidence={
   'client.jsonl':[{'fixture_id':'coreqa:test:hot:short:0','account':'hot','request_id':'r1','outcome':'success','first_ms':30}],
   'upstream.jsonl':[{'fixture_id':'coreqa:test:hot:short:0','terminal':True,'first_ms':20,'input':128,'output':16,'model':'gpt-4o-mini'}],
   'receipts.jsonl':[{'request_id':'r1','user_id':5301,'token_id':5401,'state':'settled','actual_quota':14}],
   'ledger.jsonl':[{'request_id':'r1','user_id':5301,'account':'paid','delta':-14}],
   'usage.jsonl':[{'request_id':'r1','user_id':5301,'type':2,'quota':14,'prompt_tokens':128,'completion_tokens':16,'model_name':'gpt-4o-mini','group':'default','other':json.dumps({'model_ratio':0.075,'completion_ratio':4,'group_ratio':1,'model_price':-1,'user_group_ratio':-1,'group_ratio_source':'group','cache_tokens':0})}],
   'tokens-before.jsonl':[{'id':5401,'user_id':5301,'remain_quota':1000,'used_quota':0}],
   'tokens-after.jsonl':[{'id':5401,'user_id':5301,'remain_quota':986,'used_quota':14}]}
  with tempfile.TemporaryDirectory() as d:
   mutate(evidence)
   for name,rows in evidence.items():pathlib.Path(d,name).write_text(''.join(json.dumps(x)+'\n' for x in rows))
   pathlib.Path(d,'fixture-contract.json').write_text(json.dumps(CONTRACT))
   for name in ('pricing-options-before.jsonl','pricing-options-after.jsonl'):
    pathlib.Path(d,name).write_text(''.join(json.dumps({'key':k,'value':json.dumps(v)})+'\n' for k,v in OPTIONS.items()))
   pathlib.Path(d,'balances-before.csv').write_text('5301|1000|1000|0|0|0\n');pathlib.Path(d,'balances-after.csv').write_text('5301|986|986|0|0|14\n')
   return reconcile(d)
 def test_complete(self):
  r=self.run_fixture();self.assertEqual(r['mismatch_count'],0);self.assertEqual(r['unresolved_count'],0);self.assertEqual(r['non_upstream_first_ms']['0.99'],10)
 def test_duplicate_dispatch(self):
  r=self.run_fixture(lambda x:x['upstream.jsonl'].append(copy.deepcopy(x['upstream.jsonl'][0])));self.assertIn('duplicate_upstream_dispatch',[e['reason'] for e in r['errors']])
 def test_duplicate_gateway_id(self):
  def mutate(x):
   row=copy.deepcopy(x['client.jsonl'][0]);row['fixture_id']='another-fixture';x['client.jsonl'].append(row)
  r=self.run_fixture(mutate);self.assertIn('duplicate_gateway_request_id',[e['reason'] for e in r['errors']])
 def test_missing_receipt(self):
  r=self.run_fixture(lambda x:x['receipts.jsonl'].clear());self.assertIn('missing_settled_receipt',[e['reason'] for e in r['errors']])
 def test_duplicate_log(self):
  r=self.run_fixture(lambda x:x['usage.jsonl'].append(copy.deepcopy(x['usage.jsonl'][0])));self.assertIn('usage_log_missing_duplicate_or_wrong_amount',[e['reason'] for e in r['errors']])
 def test_wrong_key(self):
  r=self.run_fixture(lambda x:x['receipts.jsonl'][0].update(token_id=5402));self.assertIn('original_account_or_key_mismatch',[e['reason'] for e in r['errors']])
 def test_duplicate_charge(self):
  r=self.run_fixture(lambda x:x['ledger.jsonl'].append(copy.deepcopy(x['ledger.jsonl'][0])));self.assertIn('ledger_net_differs_from_receipt',[e['reason'] for e in r['errors']])
 def test_undispatched_charge(self):
  def mutate(x):x['upstream.jsonl'].clear();x['client.jsonl'][0]['outcome']='gateway_reject'
  r=self.run_fixture(mutate);self.assertIn('undispatched_request_debited',[e['reason'] for e in r['errors']])
 def test_pending(self):
  r=self.run_fixture(lambda x:x['receipts.jsonl'][0].update(state='review_required'));self.assertGreater(r['unresolved_count'],0)
 def test_missing_key_debit(self):
  r=self.run_fixture(lambda x:x['tokens-after.jsonl'][0].update(remain_quota=1000,used_quota=0));self.assertIn('token_quota_or_owner_mismatch',[e['reason'] for e in r['errors']])
 def test_orphan_dispatch(self):
  r=self.run_fixture(lambda x:x['upstream.jsonl'].append({'fixture_id':'unknown','terminal':True}));self.assertIn('upstream_without_client_record',[e['reason'] for e in r['errors']])
 def test_internally_consistent_wrong_charge_cannot_supply_its_own_oracle(self):
  def mutate(x):
   x['receipts.jsonl'][0]['actual_quota']=15
   x['usage.jsonl'][0]['quota']=15
   x['ledger.jsonl'][0]['delta']=-15
   x['tokens-after.jsonl'][0].update(remain_quota=985,used_quota=15)
  r=self.run_fixture(mutate);self.assertIn('charge_differs_from_independent_price_oracle',[e['reason'] for e in r['errors']])
 def test_missing_quote_is_not_assumed_to_cost_fourteen(self):
  r=self.run_fixture(lambda x:x['usage.jsonl'][0].pop('other'));self.assertIn('unverifiable_settled_price_snapshot',[e['reason'] for e in r['errors']])
if __name__=='__main__':unittest.main()
