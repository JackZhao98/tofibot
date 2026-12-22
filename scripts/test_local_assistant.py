"""Offline protocol, consent and CLI tests. No account, server or installed CLI needed."""

import importlib.util
import io
import json
import os
import stat
import tempfile
import threading
import unittest
from contextlib import redirect_stdout
from pathlib import Path
from unittest.mock import Mock, patch

spec = importlib.util.spec_from_file_location("local_assistant", Path(__file__).with_name("local-assistant.py"))
assistant = importlib.util.module_from_spec(spec)
spec.loader.exec_module(assistant)
CODEX = "assistant.codex"
CLAUDE = "assistant.claude"
SERVER = "https://workspace.example"
TOKEN = "fake-account." + "z" * 43


class FakeDevice:
    id = "personal-1"

    def __init__(self):
        self.status = "running"
        self.results = []

    def request(self, method, path, body=None, timeout=5):
        if (method, path) == ("GET", "/jobs/test-job/status"):
            return {"status": self.status, "lease_ms": 1000, "id": "test-job", "device_id": self.id}
        if (method, path) == ("POST", "/jobs/test-job/result"):
            self.results.append(body)
            return {"accepted": True}
        raise AssertionError(path)


def job(**fields):
    return dict({"id": "test-job", "device_id": FakeDevice.id, "status": "running",
                 "action": CODEX, "bot_id": "bot-one", "args": {"prompt": "What is ice?"}}, **fields)


class CompanionTests(unittest.TestCase):
    def setUp(self):
        self.device = FakeDevice()
        self.grants = {}

    def send(self, **fields):
        return assistant.handle(self.device, job(**fields), {CODEX: "/bin/codex", CLAUDE: "/bin/claude"},
                                self.grants, threading.Event())

    def test_origin_and_redirects(self):
        self.assertEqual(assistant.origin(SERVER + "/"), SERVER)
        self.assertEqual(assistant.origin("http://127.0.0.1:1234"), "http://127.0.0.1:1234")
        for bad in ("http://not-local.example", SERVER + "/path", SERVER + "?query",
                    SERVER + "#fragment", "https://name:password@example", SERVER + "\n"):
            with self.assertRaises(ValueError):
                assistant.origin(bad)
        with patch.object(assistant.http.client, "HTTPSConnection") as factory:
            conn = factory.return_value
            conn.getresponse.return_value.status = 307
            device = assistant.Device(SERVER)
            device.id, device.token = self.device.id, TOKEN
            with self.assertRaises(OSError):
                device.request("GET", "/jobs?wait=15")
            factory.assert_called_once()
            self.assertEqual(conn.request.call_args.args[1], "/api/computers/personal-1/jobs?wait=15")
            self.assertEqual(conn.request.call_args.args[3]["Authorization"], "Bearer " + TOKEN)
            conn.close.assert_called_once()

    def test_pair_and_reuse_only_for_same_origin(self):
        with tempfile.TemporaryDirectory() as home, patch.object(Path, "home", return_value=Path(home)):
            state = assistant.State(SERVER)
            device = assistant.Device(SERVER)
            code = "q" * 24
            with patch.object(assistant.getpass, "getpass", return_value=code), patch.object(
                    device, "request", return_value={"id": self.device.id, "token": TOKEN}) as pair:
                device.connect({CLAUDE: "/bin/claude"}, state)
                self.assertEqual(pair.call_args.args[:2], ("POST", "/pair"))
                self.assertEqual(pair.call_args.args[2]["capabilities"], [CLAUDE])
            self.assertEqual(stat.S_IMODE(state.path.stat().st_mode), 0o600)
            self.assertNotIn(code, state.path.read_text())
            self.assertIsNone(assistant.State("https://other.example").read())
            device = assistant.Device(SERVER)
            with patch.object(device, "request") as update:
                device.connect({CODEX: "/bin/codex"}, state)
                update.assert_called_once_with("PATCH", "/capabilities", {"capabilities": [CODEX]})
            self.assertEqual(device.token, TOKEN)
            state.path.chmod(0o644)
            with self.assertRaises(ValueError):
                state.read()
            state.forget()
            self.assertIsNone(state.read())
            state.path.symlink_to(Path(home))
            with self.assertRaises(OSError):
                state.read()

    def test_reject_bad_questions_before_authorization(self):
        with patch.object(assistant, "authorize") as ask, patch.object(assistant, "invoke") as run:
            for args in ({"prompt": ""}, {"prompt": "a", "flags": []}, {"prompt": 9},
                         {"prompt": "\x1b[2J"}, {"prompt": "\u202eevil"}, {"prompt": "界" * 1366}):
                self.send(args=args)
            self.send(bot_id="")
            self.send(action="sandbox.exec")
            ask.assert_not_called()
            run.assert_not_called()
            self.assertEqual(self.device.results, [{"error": "assistant_invalid"}] * 8)
        self.assertTrue(assistant.plain("a" * 4096, 4096))
        with self.assertRaises(ValueError):
            json.loads('{"prompt":"first","prompt":"second"}', object_pairs_hook=assistant.unique_object)

    def test_consent_scoped_to_bot_program_and_process(self):
        with patch.object(assistant, "authorize", side_effect=[True, False, False, False]) as ask, patch.object(
                assistant, "invoke", return_value="Ice is solid water.") as run:
            self.send()
            self.send(args={"prompt": "What is steam?"})
            self.send(action=CLAUDE)
            self.send(bot_id="bot-two")
            self.grants.clear()
            self.send()
            self.assertEqual(ask.call_count, 4)
            self.assertEqual(run.call_count, 2)
            self.assertEqual(self.device.results[:2], [{"result": {"text": "Ice is solid water."}}] * 2)
            self.assertEqual(self.device.results[2:], [{"error": "assistant_denied"}] * 3)

    def test_terminal_consent_requires_exact_yes_and_escapes_name(self):
        for answer in (b"yes\n", b"y\n", b"YES\n", b"yes and more\n", b""):
            output = io.StringIO()
            with patch("termios.tcflush"), patch.object(assistant.sys, "stdin", Mock()), redirect_stdout(output), \
                    patch.object(assistant.select, "select", return_value=([1], [], [])), \
                    patch.object(assistant.os, "read", return_value=answer):
                allowed = assistant.authorize(job(bot_name="fake\x1b[2J\nname"), Mock())
            self.assertEqual(allowed, answer == b"yes\n")
            self.assertIn("What is ice?", output.getvalue())
            self.assertNotIn("\x1b", output.getvalue())

    def test_cancellation_before_consent_and_before_result(self):
        self.device.status = "cancelled"
        with patch.object(assistant, "authorize") as ask, self.assertRaises(assistant.Cancelled):
            self.send()
        ask.assert_not_called()
        self.device.status = "running"

        def cancel(*args):
            self.device.status = "expired"
            return "Do not forward"

        with patch.object(assistant, "authorize", return_value=True), patch.object(
                assistant, "invoke", side_effect=cancel), self.assertRaises(assistant.Cancelled):
            self.send()
        self.assertFalse(self.device.results)

    def test_errors_are_fixed_messages(self):
        with patch.object(assistant, "authorize", return_value=True), patch.object(
                assistant, "invoke", side_effect=[TimeoutError(TOKEN), OSError(TOKEN)]):
            self.send()
            self.send()
        self.assertEqual(self.device.results, [{"error": "assistant_timeout"}, {"error": "assistant_failed"}])

    def test_child_has_no_prompt_in_arguments_or_secrets_in_environment(self):
        for action in (CODEX, CLAUDE):
            child = Mock(returncode=0)
            child.poll.return_value = 0
            child.stdin.write.side_effect = len
            with patch.object(assistant.subprocess, "Popen", return_value=child) as spawn, \
                    patch.object(assistant.os, "set_blocking"), \
                    patch.object(assistant.os, "read", return_value=b""), \
                    patch.object(assistant.select, "select", return_value=([1], [2], [])), \
                    patch.object(assistant, "parse_reply", return_value="answer"), \
                    patch.dict(os.environ, {"SYNTHETIC_SECRET": TOKEN}):
                assistant.invoke("/bin/trusted", action, "secret $(id) @/private", Mock())
            argv = spawn.call_args.args[0]
            kwargs = spawn.call_args.kwargs
            self.assertNotIn("secret", " ".join(argv))
            self.assertNotIn(TOKEN, kwargs["env"].values())
            self.assertFalse(kwargs.get("shell"))
            self.assertTrue(kwargs["start_new_session"])
            self.assertFalse(Path(kwargs["cwd"]).exists())
            data = child.stdin.write.call_args.args[0]
            self.assertIn(b"secret $(id)", data)
            self.assertNotIn(b"@/private", data)
            if action == CODEX:
                for flag in ("shell_tool", "apps", "read-only", "mcp_servers={}", "--ignore-user-config"):
                    self.assertIn(flag, argv)
            else:
                self.assertEqual(argv[argv.index("--tools") + 1], "")
                self.assertIn("--strict-mcp-config", argv)

    @unittest.skipUnless(os.name == "posix", "local assistant needs POSIX pipes")
    def test_question_round_trip_through_real_pipes(self):
        with tempfile.TemporaryDirectory() as directory:
            program = Path(directory) / "fake-cli"
            program.write_text('''#!/usr/bin/env python3
import json, sys
question = json.loads(sys.stdin.read().split(": ", 1)[1])
assert question not in sys.argv
if "exec" in sys.argv:
    print(json.dumps({"type": "item.completed", "item": {"type": "agent_message", "text": question}}))
    print(json.dumps({"type": "turn.completed"}))
else:
    print(json.dumps({"type": "result", "subtype": "success", "is_error": False, "result": question}))
''')
            program.chmod(0o700)
            question = "这是哪一行？\n@file " + "@" * 4000
            for action in (CODEX, CLAUDE):
                with self.subTest(action=action):
                    self.assertEqual(assistant.invoke(str(program), action, question, Mock()), question)

    def test_cancellation_kills_running_process_group(self):
        child = Mock(pid=123)
        child.poll.return_value = None
        check = Mock(side_effect=[None, assistant.Cancelled()])
        with patch.object(assistant.subprocess, "Popen", return_value=child), \
                patch.object(assistant.os, "set_blocking"), patch.object(assistant.os, "killpg") as kill, \
                self.assertRaises(assistant.Cancelled):
            assistant.invoke("/bin/trusted", CODEX, "Question", check)
        kill.assert_called_once_with(child.pid, assistant.signal.SIGKILL)
        child.wait.assert_called_once()

    def test_result_only_and_no_tool_events(self):
        stream = (b'{"type":"thread.started","thread_id":"private"}\n'
                  b'{"type":"item.completed","item":{"type":"agent_message","text":"answer"}}\n'
                  b'{"type":"turn.completed"}')
        self.assertEqual(assistant.parse_reply(CODEX, stream), "answer")
        with self.assertRaises(ValueError):
            assistant.parse_reply(CODEX, stream.replace(b"agent_message", b"command_execution"))
        event = {"type": "result", "subtype": "success", "is_error": False, "result": "answer"}
        self.assertEqual(assistant.parse_reply(CLAUDE, json.dumps(event)), "answer")
        with self.assertRaises(ValueError):
            assistant.parse_reply(CLAUDE, json.dumps(dict(event, is_error=True)))

    def test_heartbeat_and_shutdown(self):
        stop = Mock()
        stop.wait.side_effect = [False, True]
        device = Mock(id="device")
        assistant.heartbeat(device, stop)
        stop.wait.assert_called_with(10)
        device.request.assert_called_once_with("POST", "/heartbeat", {"protocol_version": 1})
        device.request.side_effect = [KeyboardInterrupt(), {}]
        with patch.object(assistant.threading, "Thread"), redirect_stdout(io.StringIO()), self.assertRaises(KeyboardInterrupt):
            assistant.serve(device, {}, None)
        device.request.assert_called_with("PATCH", "/capabilities", {"capabilities": []}, timeout=2)


if __name__ == "__main__":
    unittest.main()
