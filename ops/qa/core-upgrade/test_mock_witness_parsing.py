"""Source fixtures: no listener, gateway, socket, SQL or financial proof."""
import json
import time
import unittest
from types import SimpleNamespace

from harness import observe_chat_frame, read_chat_stream, strict_json


ORIGINAL = 'chatcmpl-coreqa-' + 'a' * 32
REPLACEMENT = 'chatcmpl-coreqa-' + 'b' * 32
MARKER = 'coreqa:7fb1f051aac7:hot:long:0'


def frame(identity, *, finish=False, streaming=True):
    return {
        'id': identity,
        'object': 'chat.completion.chunk' if streaming else 'chat.completion',
        'choices': [{
            'index': 0,
            'delta' if streaming else 'message': {'content': '' if finish and streaming else 'synthetic'},
            'finish_reason': 'stop' if finish else None,
        }],
    }


def event(payload):
    if not isinstance(payload, bytes):
        payload = json.dumps(payload).encode('ascii')
    return b'data: ' + payload + b'\n\n'


def fake_response(wire):
    async def lines():
        for line in wire.splitlines(keepends=True):
            yield line
    return SimpleNamespace(content=lines())


class MockWitnessParsingTest(unittest.IsolatedAsyncioTestCase):
    async def test_stream_witness_is_from_wire_and_not_from_marker(self):
        row = {'fixture_id': MARKER, 'request_id': 'synthetic-local-gateway-id'}
        wire = b': PING\n\n' + event(frame(ORIGINAL)) + event(frame(ORIGINAL, finish=True)) + event(b'[DONE]')
        self.assertTrue(await read_chat_stream(fake_response(wire), row, time.perf_counter()))
        self.assertEqual(row['upstream_attempt_id'], ORIGINAL)
        self.assertEqual(row['request_id'], 'synthetic-local-gateway-id')
        self.assertNotEqual(row['upstream_attempt_id'], row['fixture_id'])

    async def test_partial_stream_keeps_observed_attempt_but_is_not_success(self):
        row = {'fixture_id': MARKER}
        wire = event(frame(ORIGINAL)) + event(frame(ORIGINAL, finish=True))
        self.assertFalse(await read_chat_stream(fake_response(wire), row, time.perf_counter()))
        self.assertEqual(row['upstream_attempt_id'], ORIGINAL)

    async def test_stream_rejects_replacement_and_post_terminal_data(self):
        start = event(frame(ORIGINAL))
        for rest in (
            event(frame(REPLACEMENT, finish=True)) + event(b'[DONE]'),
            event(frame(ORIGINAL, finish=True)) + event(b'[DONE]') + event(frame(ORIGINAL)),
            b'event: error\n' + event({'error': {'type': 'synthetic'}}),
        ):
            with self.subTest(rest=rest):
                row = {'fixture_id': MARKER}
                with self.assertRaises(ValueError):
                    await read_chat_stream(fake_response(start + rest), row, time.perf_counter())
                self.assertEqual(row['upstream_attempt_id'], ORIGINAL)

    async def test_numbered_frames_require_exact_content_order_and_count(self):
        def content(text):
            item = frame(ORIGINAL)
            item['choices'][0]['delta']['content'] = text
            return event(item)
        start = content('synthetic ')
        end = event(frame(ORIGINAL, finish=True)) + event(b'[DONE]')
        for parts, ok in [([' [000]', ' [001]'], True), ([' [000]'], False)]:
            wire = start + b''.join(content(p) for p in parts) + end
            self.assertEqual(ok, await read_chat_stream(fake_response(wire), {}, time.perf_counter(), 2))
        for wrong in (' [001]', 'modified'):
            with self.assertRaises(ValueError):
                await read_chat_stream(fake_response(start + content(wrong) + end), {}, time.perf_counter(), 2)

    def test_buffered_witness_is_exact_native_id(self):
        row = {'fixture_id': MARKER}
        self.assertTrue(observe_chat_frame(row, frame(ORIGINAL, finish=True, streaming=False), time.perf_counter(), 'message'))
        self.assertEqual(row['upstream_attempt_id'], ORIGINAL)
        for invalid in (MARKER, None, 42, ORIGINAL + 'extra'):
            with self.subTest(invalid=invalid):
                row = {'fixture_id': MARKER}
                with self.assertRaises(ValueError):
                    observe_chat_frame(row, frame(invalid, finish=True, streaming=False), time.perf_counter(), 'message')
                self.assertNotIn('upstream_attempt_id', row)

    def test_duplicate_json_members_cannot_replace_attempt_witness(self):
        duplicate_ids = ('{"id":"' + ORIGINAL + '","id":"' + REPLACEMENT + '"}').encode('ascii')
        with self.assertRaises(ValueError):
            strict_json(duplicate_ids)
