import copy
import json
import unittest

from ack_loss_evidence import verify_ack_loss_raw
from analytics_evidence import digest


def fixture():
    sources, wires = [], []
    for key in ("recovery-a", "recovery-b"):
        event = {"request_id": key, "user_id": 7, "token_id": 9, "source": "wallet", "actual_quota": 14,
                 "version": 1, "created_at": 1764547501, "settled_at": 1764547501, "delivered_at": 0}
        event["payload_hash"] = digest([event[field] for field in ("version", "request_id", "user_id", "token_id", "source", "actual_quota", "settled_at")])
        sources.append(event)
        row = {key: value for key, value in event.items() if key not in ("token_id", "created_at", "delivered_at", "payload_hash")}
        row["namespace"] = "fixture"
        row["payload_hash"] = digest([row[field] for field in ("namespace", "request_id", "user_id", "source", "actual_quota", "settled_at", "version")])
        wires.append(row)
    phases = []
    for stage in range(3):
        deliveries = [{"sink_id": "fixture", "request_id": row["request_id"], "payload_hash": row["payload_hash"],
                       "generation": stage + 1, "failure_count": min(stage + 1, 2), "lease_until": 1764547800,
                       "delivered_at": 1764547700 if stage == 2 else 0, "failure_code": "" if stage == 2 else "insert_unconfirmed",
                       "retry_after": 0 if stage == 2 else 1764547800} for row in sources]
        phases.append({"phase": stage, "pg_source": [json.dumps(row) for row in sources], "pg_deliveries": [json.dumps(row) for row in deliveries],
                       "billing_events": "\n".join(json.dumps(row) for row in wires * stage),
                       "billing_events_current": "\n".join(json.dumps(row) for row in wires) if stage else "", "billing_event_conflicts": ""})
    confirmations = [{"phase": stage, "requested_query_id": str(stage) + row["request_id"], "confirmed_query_id": str(stage) + row["request_id"],
                      "status": 200, "reply_dropped": stage == 1, "payload_jsonl": json.dumps(row)} for stage in (1, 2) for row in wires]
    return {"schema": "projection-ack-loss-v1", "controlled_fixture_leases": True, "clickhouse_version": "26.11.12.3",
            "postgres_settings": json.dumps({"server_version_num": "180006", "fsync": "on", "synchronous_commit": "on", "full_page_writes": "on", "address": "127.0.0.1"}),
            "phases": phases, "confirmed_inserts": confirmations}


class AckLossEvidenceTest(unittest.TestCase):
    def test_actual_pg_inet_text_representation_is_exact_literal_loopback(self):
        for address, accepted in (("127.0.0.1/32", True), ("127.0.0.1", True), ("127.0.0.1/24", False), ("127.0.0.2/32", False), ("192.0.2.1/32", False)):
            data = fixture()
            settings = json.loads(data["postgres_settings"])
            settings["address"] = address
            data["postgres_settings"] = json.dumps(settings)
            if accepted:
                self.assertEqual(verify_ack_loss_raw(data)["identical_raw_replays"], 2)
            else:
                with self.subTest(address=address), self.assertRaises(ValueError):
                    verify_ack_loss_raw(data)

    def test_exact_confirmed_lost_reply_and_duplicate_tuples_pass(self):
        self.assertEqual(verify_ack_loss_raw(fixture()), {"original_ids": 2, "confirmed_inserts_with_dropped_response": 2,
                                                        "identical_raw_replays": 2, "canonical_rows": 2, "controlled_fixture_leases": True})

    def test_lost_reply_cannot_be_a_failure_before_real_insert(self):
        mutations = (lambda d: d["confirmed_inserts"][0].update(status=503),
                     lambda d: d["confirmed_inserts"][0].update(confirmed_query_id="other"),
                     lambda d: d["confirmed_inserts"][0].update(reply_dropped=False),
                     lambda d: d["phases"][1].update(billing_events=""),
                     lambda d: d.update(controlled_fixture_leases=False))
        for mutation in mutations:
            data = fixture()
            mutation(data)
            with self.subTest(mutation=mutation), self.assertRaises(ValueError):
                verify_ack_loss_raw(data)

    def test_original_source_cursor_and_all_raw_copies_are_preserved(self):
        data = fixture()
        original = data["phases"][2]["pg_source"][0]
        changed = json.loads(original)
        changed["delivered_at"] = 100
        data["phases"][2]["pg_source"][0] = json.dumps(changed)
        with self.assertRaises(ValueError):
            verify_ack_loss_raw(data)
        data = fixture()
        data["phases"][2]["billing_events"] = data["phases"][1]["billing_events"]
        with self.assertRaises(ValueError):
            verify_ack_loss_raw(data)
        data = fixture()
        row = json.loads(data["phases"][2]["billing_events"].splitlines()[0])
        row["actual_quota"] += 1
        data["phases"][2]["billing_events"] += "\n" + json.dumps(row)
        with self.assertRaises(ValueError):
            verify_ack_loss_raw(data)

    def test_ack_receipt_generation_and_lease_window_are_real(self):
        for field, value in (("generation", 2), ("lease_until", 1), ("delivered_at", 0), ("failure_count", 0), ("payload_hash", "a" * 64)):
            data = fixture()
            row = json.loads(data["phases"][2]["pg_deliveries"][0])
            row[field] = value
            data["phases"][2]["pg_deliveries"][0] = json.dumps(row)
            with self.subTest(field=field), self.assertRaises(ValueError):
                verify_ack_loss_raw(data)


if __name__ == "__main__":
    unittest.main()
