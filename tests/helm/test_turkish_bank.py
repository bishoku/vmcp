"""Turkish playground identity, coverage and access regressions."""
import json
import re
import unittest

from test_playground import MemoryAPI, args, p
import turkish_bank as bank


class TurkishBankTests(unittest.TestCase):
    def setUp(self):
        self.options = args()
        self.options.turkish_bank = True
        self.options.keycloak = False

    def test_customer_graph(self):
        ops = bank.operations()
        ids = ops['list_customer_ids']
        self.assertEqual(ids['parameters'], [])
        result = ids['mockRules'][0]['response']['jsonBody']
        self.assertEqual(result, dict(total=20, customerIds=list(bank.PROFILES)))
        self.assertEqual(len(set(result['customerIds'])), 20)
        self.assertEqual(len({a['iban'] for a in bank.ACCOUNTS.values()}), 20)
        for cid, profile in bank.PROFILES.items():
            self.assertEqual(bank.BRANCHES[profile['homeBranchId']]['city'], profile['city'])
            for field, table in [('accountIds', bank.ACCOUNTS), ('cardIds', bank.CARDS), ('loanIds', bank.LOANS)]:
                for key in profile[field]:
                    self.assertEqual(table[key]['customerId'], cid)
            iban = bank.ACCOUNTS[profile['accountIds'][0]]['iban']
            self.assertRegex(iban, '^TR[0-9]{24}$')
            self.assertEqual(int(iban[4:] + '2927' + iban[2:4]) % 97, 1)
            patterns = [r['request']['queryParameters']['query']['matches'] for r in ops['search_customers']['mockRules']]
            self.assertEqual(sum(bool(re.fullmatch(pattern, profile['fullName'])) for pattern in patterns), 1)

    def test_coverage_and_permissions(self):
        api, ledger = MemoryAPI(), {}
        p.seed(api, self.options, self.fail, ledger)
        servers = api.data['virtual-servers']
        self.assertEqual(len(servers), 41)
        aggregate, = [s for s in servers if s['omniEnabled']]
        self.assertEqual(aggregate['slug'], 'meridian-tr-omni')
        self.assertTrue(aggregate['authRequired'])
        self.assertEqual(api.data['agent-keys'], [])
        self.assertEqual(len(api.data['upstreams']), 20)
        self.assertNotRegex(json.dumps(api.data), 'GBP|CHAPS|BACS|SONIA|sortCode|en-GB')
        approvals = {(g['upstream'], g['tool']) for g in api.data['tool-grants']
                     if g['virtualServer'] == aggregate['slug'] and g['status'] == 'approved'}
        tools = {(t['upstream'], t['tool']) for t in aggregate['tools']}
        self.assertEqual(approvals, tools)
        self.assertEqual(len(tools), 69)
        for upstream in api.data['upstreams']:
            for op in upstream['rest']['operations']:
                self.assertIn((upstream['slug'], op['name']), tools)
                self.assertTrue(0 < len(op['mockRules']) <= 20)
                for rule in op['mockRules']:
                    self.assertNotIn('}}}', rule['response'].get('body', ''))
        api.writes.clear()
        p.seed(api, self.options, self.fail, ledger)
        self.assertFalse(api.writes)

    def test_refuse_mixed_data_before_writing(self):
        api = MemoryAPI()
        api.data['upstreams'].append(dict(slug='customer-master'))
        with self.assertRaisesRegex(ValueError, 'Conflicting resource'):
            p.seed(api, self.options, self.fail)
        self.assertFalse(api.writes)
