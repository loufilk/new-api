"""Pure synthetic first-attempt disclosure fixtures; no services or load."""
import copy
import unittest

from gates import (CHAT_ENDPOINT, CONTROL_ONLY_LOAD_PROFILE, FORMAL_PROFILE, RETRY_COUNT_SCOPE,
                   cohort_deltas, cohort_evidence, formal_cohort_findings, formal_profile_findings,
                   load_findings, raw_findings, schedule_counts)
import test_gates


class CohortEvidenceTest(unittest.TestCase):
    def fixture(self):
        summary, clients, _ = test_gates.LoadGateTest().raw_sample()
        return summary, clients

    def test_disjoint_schedule_recounts_and_keeps_zeroes(self):
        summary, clients = self.fixture()
        groups = cohort_evidence(summary, clients)
        self.assertEqual({key: group['scheduled'] for key, group in groups.items()},
                         {'control': 1, 'hot_short': 89, 'hot_sse': 10})
        for group in groups.values():
            self.assertEqual(group['started'], group['scheduled'])
            self.assertEqual(group['first_success'], group['scheduled'])
            self.assertEqual(group['first_success_percent_of_scheduled'], 100)
            self.assertEqual(group['first_failure'], 0)
            self.assertEqual(group['missing'], 0)

    def test_aggregate_success_does_not_hide_failed_control_cohort(self):
        summary, clients = self.fixture()
        clients[-1].update(outcome='gateway_reject', status=429, terminal=False)
        summary['outcomes'] = {'success': 99, 'gateway_reject': 1}
        self.assertEqual(load_findings(summary), [])  # Existing threshold stays 99%.
        self.assertEqual(formal_cohort_findings(summary, clients),
                         ["control has fewer than 99 percent first-attempt successes"])
        groups = cohort_evidence(summary, clients)
        self.assertEqual(groups['control']['first_success_percent_of_scheduled'], 0)
        self.assertEqual(groups['control']['first_reject'], 1)
        self.assertEqual(groups['hot_short']['first_success_percent_of_scheduled'], 100)
        exact_example = dict(FORMAL_PROFILE, arrival_seconds=1800, interrupted=False,
                             retry_count=0, outcomes={'success': 90882, 'gateway_reject': 918})
        self.assertEqual(load_findings(exact_example), [])
        self.assertEqual(882 * 100 / 1800, 49)

    def test_each_formal_cohort_has_its_own_first_attempt_gate(self):
        summary, clients = self.fixture()
        self.assertEqual(formal_cohort_findings(summary, clients), [])
        for index, cohort in ((0, "hot_sse"), (1, "hot_short"), (-1, "control")):
            with self.subTest(cohort=cohort):
                changed = copy.deepcopy(clients)
                changed[index].update(outcome="gateway_reject", status=429, terminal=False)
                self.assertEqual(formal_cohort_findings(summary, changed),
                                 [cohort + " has fewer than 99 percent first-attempt successes"])
        self.assertTrue(formal_cohort_findings(summary, []))

    def test_reject_failure_unsent_and_missing_are_not_success(self):
        summary, clients = self.fixture()
        clients[0].update(outcome='stream_failure', terminal=False)
        clients[1].update(outcome='client_error', terminal=False)
        clients[2].update(outcome='generator_unsent')
        for key in ('started_ms', 'request_id', 'upstream_attempt_id'):
            clients[2].pop(key)
        clients.pop(3)
        groups = cohort_evidence(summary, clients)
        self.assertEqual(groups['hot_sse']['first_failure'], 1)
        self.assertEqual(groups['hot_short']['first_failure'], 1)
        self.assertEqual(groups['hot_short']['generator_unsent'], 1)
        self.assertEqual(groups['hot_short']['missing'], 1)
        self.assertEqual(groups['hot_short']['scheduled'], 89)
        self.assertEqual(groups['hot_short']['started'], 87)
        self.assertEqual(groups['hot_short']['first_success'], 86)
        self.assertEqual(sum(group['observed'] for group in groups.values()), 99)

    def test_ambiguous_assignment_or_clock_is_never_silently_grouped(self):
        summary, clients = self.fixture()
        mutations = (
            lambda rows: rows.append(copy.deepcopy(rows[0])),
            lambda rows: rows[0].update(account='control'),
            lambda rows: rows[0].update(stream=False),
            lambda rows: rows[0].update(attempt=2),
            lambda rows: rows[0].update(attempt=True),
            lambda rows: rows[0].update(started_ms=float('nan')),
            lambda rows: rows[0].pop('started_ms'),
            lambda rows: rows[0].update(scheduled_ms=True),
            lambda rows: rows[0].update(outcome='success_after_replay'),
            lambda rows: rows[0].update(outcome='generator_unsent'),
        )
        for mutate in mutations:
            with self.subTest(mutation=mutate):
                changed = copy.deepcopy(clients)
                mutate(changed)
                with self.assertRaises(ValueError):
                    cohort_evidence(summary, changed)

    def test_full_scheduled_denominator_is_retained_without_rows(self):
        groups = cohort_evidence(dict(FORMAL_PROFILE, run='123456abcdef'), [])
        self.assertEqual({key: group['missing'] for key, group in groups.items()},
                         {'control': 1800, 'hot_short': 81000, 'hot_sse': 9000})
        self.assertTrue(all(group['first_success_percent_of_scheduled'] == 0 for group in groups.values()))
        summary, clients = self.fixture()
        summary['control_rpm'] = 0
        groups = cohort_evidence(summary, [row for row in clients if row['account'] == 'hot'])
        self.assertIsNone(groups['control']['first_success_percent_of_scheduled'])

    def test_control_only_has_an_independent_nonempty_schedule(self):
        schedule = dict(FORMAL_PROFILE, rpm=0)
        with self.assertRaises(ValueError):
            schedule_counts(schedule)
        schedule['load_profile'] = CONTROL_ONLY_LOAD_PROFILE
        self.assertEqual(schedule_counts(schedule), {'hot': 0, 'control': 1800})
        for wrong in ({'rpm': 1}, {'rpm': True}, {'control_rpm': 0}, {'control_rpm': -1},
                      {'control_rpm': 1, 'plateau_seconds': 1}, {'load_profile': 'typo'}):
            with self.subTest(wrong=wrong), self.assertRaises(ValueError):
                schedule_counts(dict(schedule, **wrong))
        self.assertTrue(formal_profile_findings(dict(schedule, arrival_seconds=1800, planned=1800)))
        self.assertIn('formal qualification requires the standard load profile',
                      formal_profile_findings(dict(FORMAL_PROFILE, arrival_seconds=1800,
                                                   load_profile=CONTROL_ONLY_LOAD_PROFILE)))
        self.assertTrue(formal_profile_findings(dict(FORMAL_PROFILE, arrival_seconds=1800, rpm=10000)))
        self.assertTrue(formal_profile_findings(dict(FORMAL_PROFILE, arrival_seconds=1800,
                                                    endpoint='/v1/responses')))

    def test_control_only_empty_hot_is_not_missing_control(self):
        summary, clients = self.fixture()
        summary.update(load_profile=CONTROL_ONLY_LOAD_PROFILE, rpm=0, planned=1,
                       planned_by_account={'hot': 0, 'control': 1}, endpoint=CHAT_ENDPOINT,
                       retry_count_scope=RETRY_COUNT_SCOPE, transport_retries=None,
                       settlement_replays=None, outcomes={'success': 1})
        control = clients[-1:]
        groups = cohort_evidence(summary, control)
        for name in ('hot_short', 'hot_sse'):
            self.assertEqual(groups[name]['scheduled'], 0)
            self.assertEqual(groups[name]['missing'], 0)
            self.assertIsNone(groups[name]['first_success_percent_of_scheduled'])
        self.assertEqual(groups['control']['first_success_percent_of_scheduled'], 100)
        absent = cohort_evidence(summary, [])['control']
        self.assertEqual(absent['missing'], 1)
        self.assertEqual(absent['first_success_percent_of_scheduled'], 0)
        with self.assertRaises(ValueError):
            cohort_evidence(summary, clients)  # Hot evidence is an invalid schedule index.
        self.assertEqual(load_findings(summary), [])
        ledger = {'evidence_schema': 2, 'clients': 1, 'success_checked': 1, 'paired_first_timings': 1,
                  'undispatched_rejects_checked': 0, 'mismatch_count': 0, 'unresolved_count': 0}
        self.assertEqual(raw_findings(summary, control, ledger), [])
        self.assertTrue(raw_findings(summary, [], ledger))
        for wrong in ({'planned_by_account': {'hot': False, 'control': 1}},
                      {'planned_by_account': {'hot': 0, 'control': 0}}, {'endpoint': '/v1/messages'},
                      {'retry_count_scope': 'all_transport'}, {'retry_count': 1},
                      {'transport_retries': 0}, {'settlement_replays': 0}):
            self.assertTrue(load_findings(dict(summary, **wrong)))
        for field in ('endpoint', 'retry_count_scope', 'planned_by_account', 'transport_retries', 'settlement_replays'):
            incomplete = summary.copy()
            incomplete.pop(field)
            self.assertTrue(load_findings(incomplete))

    def test_transport_ids_are_unique_across_all_cohorts(self):
        summary, clients = self.fixture()
        for key in ('request_id', 'upstream_attempt_id'):
            for invalid in ('', 'invalid witness\n', clients[0][key]):
                with self.subTest(key=key, invalid=invalid):
                    changed = copy.deepcopy(clients)
                    changed[-1][key] = invalid  # Control reuses a hot SSE witness.
                    with self.assertRaisesRegex(ValueError, 'identity'):
                        cohort_evidence(summary, changed)

    def test_first_success_requires_both_ids_and_terminal_http_200(self):
        summary, clients = self.fixture()
        for bad in ({'request_id': None}, {'upstream_attempt_id': None}, {'status': 500},
                    {'status': 200.0}, {'terminal': False}, {'terminal': 1}):
            with self.subTest(bad=bad):
                changed = copy.deepcopy(clients)
                changed[-1].update(bad)
                with self.assertRaisesRegex(ValueError, 'terminal HTTP success'):
                    cohort_evidence(summary, changed)

    def test_delta_is_candidate_minus_baseline_with_percentage_points(self):
        summary, clients = self.fixture()
        baseline = cohort_evidence(summary, clients)
        clients[-1].update(outcome='gateway_reject')
        candidate = cohort_evidence(summary, clients)
        delta = cohort_deltas(baseline, candidate)
        self.assertEqual(delta['control']['first_success'], -1)
        self.assertEqual(delta['control']['first_reject'], 1)
        self.assertEqual(delta['control']['first_success_percentage_points'], -100)
        self.assertEqual(delta['hot_short']['first_success'], 0)
        self.assertIsNone(cohort_deltas(None, candidate))

    def test_saved_aggregate_outcomes_do_not_override_raw_cohorts(self):
        summary, clients = self.fixture()
        expected = cohort_evidence(summary, clients)
        summary['outcomes'] = {'success': 987654321}
        self.assertEqual(cohort_evidence(summary, clients), expected)


if __name__ == '__main__':
    unittest.main()
