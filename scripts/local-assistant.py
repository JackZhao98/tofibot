#!/usr/bin/env python3
"""Pair a text-only Codex or Claude Code helper with TOFI on macOS or Linux.

Run python3 scripts/local-assistant.py https://your-server in a terminal.
Use --remember on both runs to reuse the device. Ctrl-C stops serving and
clears all local grants. Remove the device in Settings > Environments to
revoke its token and free its slot. --forget only deletes the local copy.
"""

import argparse
import getpass
import hashlib
import http.client
import json
import os
import re
import select
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import threading
import time
import unicodedata
from contextlib import suppress
from pathlib import Path
from urllib.parse import urlsplit

QUESTION = ("Answer this question as text only. Do not use tools, files, "
            "commands, memory, external services or integrations.")
FLAGS = {
    "assistant.codex": [
        "exec", "--ephemeral", "--ignore-user-config",
        "--skip-git-repo-check", "--sandbox", "read-only", "--json",
        "--disable", "shell_tool", "--disable", "shell_snapshot",
        "--disable", "apps", "--disable", "hooks", "--disable", "memories",
        "--disable", "multi_agent", "--disable", "remote_plugin",
        "-c", "mcp_servers={}", "-c", 'web_search="disabled"',
        "-c", "skills.include_instructions=false", "-c", "project_doc_max_bytes=0",
        "-c", "developer_instructions=" + json.dumps(QUESTION), "-",
    ],
    "assistant.claude": [
        "--print", "--output-format", "json", "--tools", "",
        "--strict-mcp-config", "--disallowedTools", "mcp__*",
        "--safe-mode", "--restricted", "--disable-slash-commands",
        "--no-session-persistence", "--permission-mode", "dontAsk",
        "--system-prompt", QUESTION,
    ],
}
MAX_REPLY = 16384
MAX_DATA = 262144
SECRET = re.compile(r"[a-zA-Z0-9_.-]{20,128}")
IDENTIFIER = re.compile(r"[a-zA-Z0-9_-]{1,128}")


class Revoked(Exception):
    pass


class Cancelled(Exception):
    pass


def origin(value):
    # Use one origin, never a redirect, a URL with credentials or a proxy.
    if not re.fullmatch(r"https?://[a-zA-Z0-9.\[\]:-]+/?", value):
        raise ValueError()
    url = urlsplit(value)
    if not url.hostname or url.port == 0 or url.netloc.endswith(":"):
        raise ValueError()
    if url.scheme != "https" and url.hostname not in ("localhost", "127.0.0.1", "::1"):
        raise ValueError()
    return value.rstrip("/").lower()


def unique_object(pairs):
    obj = dict(pairs)
    if len(obj) != len(pairs):
        raise ValueError()
    return obj


class Device:
    def __init__(self, server):
        self.server = origin(server)
        self.id = self.token = ""

    def request(self, method, path, body=None, timeout=5):
        url = urlsplit(self.server)
        connection = http.client.HTTPSConnection if url.scheme == "https" else http.client.HTTPConnection
        conn = connection(url.hostname, url.port, timeout=timeout)
        headers = {"Content-Type": "application/json"}
        if self.id:
            path = "/" + self.id + path
            headers["Authorization"] = "Bearer " + self.token
        try:
            conn.request(method, "/api/computers" + path,
                         None if body is None else json.dumps(body).encode(), headers)
            response = conn.getresponse()
            if response.status == 401:
                raise Revoked()
            if response.status not in (200, 201):
                raise OSError()
            raw = response.read(MAX_DATA + 1)
            if len(raw) > MAX_DATA:
                raise ValueError()
            data = json.loads(raw, object_pairs_hook=unique_object)
            if not isinstance(data, dict):
                raise ValueError()
            return data
        finally:
            conn.close()

    def connect(self, programs, state):
        caps = sorted(programs)
        saved = state.read() if state else None
        if saved is None:
            code = getpass.getpass("One-time TOFI pairing code: ").strip()
            if not SECRET.fullmatch(code):
                raise ValueError()
            data = self.request("POST", "/pair", {
                "code": code, "name": "Local assistant", "platform": sys.platform,
                "capabilities": caps,
            })
        else:
            data = saved
        if not IDENTIFIER.fullmatch(data["id"]) or not SECRET.fullmatch(data["token"]):
            raise ValueError()
        self.id, self.token = data["id"], data["token"]
        if saved is not None:
            self.request("PATCH", "/capabilities", {"capabilities": caps})
        elif state:
            state.save(self.id, self.token)


class State:
    """Store only this origin's TOFI device identity, never a CLI credential."""

    def __init__(self, server):
        directory = Path.home() / ".tofi-local-assistant"
        directory.mkdir(mode=0o700, exist_ok=True)
        meta = directory.lstat()
        if (not stat.S_ISDIR(meta.st_mode) or meta.st_uid != os.getuid()
                or meta.st_mode & 0o077):
            raise ValueError()
        self.path = directory / (hashlib.sha256(server.encode()).hexdigest() + ".json")

    def read(self):
        try:
            fd = os.open(self.path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
        except FileNotFoundError:
            return None
        with os.fdopen(fd) as stream:
            meta = os.fstat(fd)
            if (not stat.S_ISREG(meta.st_mode) or meta.st_uid != os.getuid()
                    or meta.st_mode & 0o077 or meta.st_size > 512):
                raise ValueError()
            return json.load(stream)

    def save(self, device_id, token):
        fd = os.open(self.path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "w") as stream:
            json.dump({"id": device_id, "token": token}, stream)

    def forget(self):
        with suppress(FileNotFoundError):
            self.path.unlink()


def plain(value, limit):
    if not isinstance(value, str) or not value.strip() or len(value) > limit:
        return False
    if any(ch not in "\n\t" and unicodedata.category(ch) in ("Cc", "Cf", "Cs", "Zl", "Zp")
           for ch in value):
        return False
    return len(value.encode()) <= limit


def parse_reply(action, data):
    # Forward only the assistant's answer. Never send stdout, stderr, logs,
    # tool events, usage, identifiers or a sign-in error to TOFI.
    if action == "assistant.claude":
        event = json.loads(data)
        if event["type"] != "result" or event["subtype"] != "success" or event["is_error"] is not False:
            raise ValueError()
        text = event["result"]
    else:
        text = None
        done = False
        for line in data.splitlines():
            event = json.loads(line)
            kind = event["type"]
            if done:
                raise ValueError()
            if kind in ("item.started", "item.completed"):
                item = event["item"]
                if item["type"] not in ("agent_message", "reasoning"):
                    raise ValueError()
                if kind == "item.completed" and item["type"] == "agent_message":
                    text = item["text"]
            elif kind == "turn.completed":
                done = True
            elif kind not in ("thread.started", "turn.started"):
                raise ValueError()
        if not done:
            raise ValueError()
    if not plain(text, MAX_REPLY):
        raise ValueError()
    return text


def invoke(program, action, prompt, check):
    # Keep CLI-owned sign-in available. No API keys, device secrets, hooks,
    # loader overrides or arbitrary environment settings are forwarded.
    env = {"HOME": str(Path.home()), "PATH": search_path(), "LANG": "en_US.UTF-8"}
    # Quote the question as data, including any CLI file mention or slash command.
    data = "Question (JSON string): " + json.dumps(prompt, ensure_ascii=False).replace("@", r"\u0040")
    with tempfile.TemporaryDirectory(prefix="tofi-ask-") as cwd:
        check(force=True)
        child = subprocess.Popen(
            [program, *FLAGS[action]], cwd=cwd, env=env, start_new_session=True, bufsize=0,
            stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
        )
        try:
            # A wedged CLI may never read stdin. Keep checking the lease even
            # while a quoted question is larger than the OS pipe buffer.
            pending = data.encode()
            os.set_blocking(child.stdin.fileno(), False)
            output = bytearray()
            while True:
                check()
                readable, writable, _ = select.select(
                    [child.stdout], [child.stdin] if pending else [], [], 0.1)
                if writable:
                    pending = pending[child.stdin.write(pending) or 0:]
                    if not pending:
                        child.stdin.close()
                if not readable:
                    continue
                chunk = os.read(child.stdout.fileno(), 8192)
                if not chunk:
                    break
                output.extend(chunk)
                if len(output) > MAX_DATA:
                    raise ValueError()
            while child.poll() is None:
                check()
                time.sleep(0.1)
            if child.returncode or pending:
                raise ValueError()
            return parse_reply(action, bytes(output))
        finally:
            if child.poll() is None:
                with suppress(ProcessLookupError):
                    os.killpg(child.pid, signal.SIGKILL)
                child.wait()
            child.stdout.close()
            with suppress(OSError):
                child.stdin.close()


def authorize(job, check):
    import termios
    # Clear input typed for an earlier, cancelled question. Use only a real TTY.
    termios.tcflush(sys.stdin.fileno(), termios.TCIFLUSH)
    print("\nBot", repr(job.get("bot_name", "")), "(" + job["bot_id"] + ")")
    print("Program:", job["action"].split(".")[1])
    print("Question:", repr(job["args"]["prompt"]))
    print("Allow this Bot to send this and further approved questions to this CLI's provider")
    print("and return the answers to TOFI until you stop this process? Usage may be billed.")
    print("Type yes to allow, anything else to refuse: ", end="", flush=True)
    while True:
        check()
        if select.select([sys.stdin], [], [], 0.1)[0]:
            return os.read(sys.stdin.fileno(), 1024) == b"yes\n"


def handle(device, job, programs, grants, stop):
    if (job["device_id"] != device.id or not IDENTIFIER.fullmatch(job["id"])
            or job["status"] != "running"):
        raise ValueError()
    path = "/jobs/" + job["id"]
    deadline = time.monotonic() + 54
    renew = 0

    def check(force=False):
        nonlocal renew
        now = time.monotonic()
        if stop.is_set():
            raise Cancelled()
        if now >= deadline:
            raise TimeoutError()
        if force or now >= renew:
            status = device.request("GET", path + "/status", timeout=0.5)
            if (status["id"] != job["id"] or status["device_id"] != device.id
                    or status["status"] != "running" or type(status["lease_ms"]) is not int):
                raise Cancelled()
            lease = min(status["lease_ms"], 1000) / 1000
            if time.monotonic() >= now + lease or stop.is_set():
                raise Cancelled()
            renew = now + lease * 0.45

    action, args, bot = job["action"], job["args"], job.get("bot_id") or ""
    key = (bot, action)
    result = {"error": "assistant_invalid"}
    if (action in programs and IDENTIFIER.fullmatch(bot) and isinstance(args, dict)
            and set(args) == {"prompt"} and plain(args["prompt"], 4096)):
        try:
            check()
            if key not in grants:
                grant = authorize(job, check)
                check(force=True)
                grants[key] = grant
            if grants[key]:
                text = invoke(programs[action], action, args["prompt"], check)
                result = {"result": {"text": text}}
            else:
                result = {"error": "assistant_denied"}
        except TimeoutError:
            result = {"error": "assistant_timeout"}
        except (ValueError, TypeError, KeyError, OSError, subprocess.SubprocessError):
            result = {"error": "assistant_failed"}
    deadline += 2
    check(force=True)
    device.request("POST", path + "/result", result)


def heartbeat(device, stop):
    while not stop.wait(10):
        try:
            device.request("POST", "/heartbeat", {"protocol_version": 1})
        except (OSError, ValueError, Revoked, http.client.HTTPException):
            stop.set()


def search_path():
    return os.pathsep.join(p for p in os.get_exec_path() if os.path.isabs(p))


def serve(device, programs, state):
    grants, stop = {}, threading.Event()
    try:
        device.connect(programs, state)
        print("Paired. Ctrl-C stops serving and clears your grants.")
        print("Remove Local assistant under Settings > Environments to revoke and free its slot.")
        threading.Thread(target=heartbeat, args=(device, stop), daemon=True).start()
        while not stop.is_set():
            job = device.request("GET", "/jobs?wait=15", timeout=20)["job"]
            if job is not None:
                try:
                    handle(device, job, programs, grants, stop)
                except Cancelled:
                    print("\nQuestion cancelled.")
        raise OSError()
    finally:
        stop.set()
        if device.id:
            with suppress(OSError, ValueError, Revoked, http.client.HTTPException):
                device.request("PATCH", "/capabilities", {"capabilities": []}, timeout=2)


def interrupt(signum, frame):
    raise KeyboardInterrupt()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("server")
    options = parser.add_mutually_exclusive_group()
    options.add_argument("--remember", action="store_true", help="save and reuse the device token in ~/.tofi-local-assistant")
    options.add_argument("--forget", action="store_true", help="remove the saved token for this server")
    args = parser.parse_args()
    if sys.platform not in ("darwin", "linux"):
        sys.exit("Use a macOS or Linux terminal.")
    state = None
    try:
        device = Device(args.server)
        if args.forget or args.remember:
            state = State(device.server)
        if args.forget:
            state.forget()
            print("Local token forgotten. Revoke the device in Settings > Environments.")
            return
        if not all(stream.isatty() for stream in (sys.stdin, sys.stdout, sys.stderr)):
            sys.exit("Run in an interactive terminal without redirection.")
        programs = {}
        for action in FLAGS:
            path = shutil.which(action.split(".")[1], path=search_path())
            if path:
                programs[action] = path
        if not programs:
            sys.exit("No codex or claude program on PATH.")
        print("Server:", device.server, "Programs:", ", ".join(programs))
        signal.signal(signal.SIGHUP, interrupt)
        signal.signal(signal.SIGTERM, interrupt)
        serve(device, programs, state)
    except KeyboardInterrupt:
        print("\nStopped.")
    except Revoked:
        if state:
            state.forget()
        sys.exit("Device authorization ended. Pair again with a new code.")
    except (ValueError, OSError, TypeError, KeyError, EOFError, RecursionError, http.client.HTTPException):
        sys.exit("Connection or pairing failed. Check the server origin, device and pairing code.")


if __name__ == "__main__":
    main()
