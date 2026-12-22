#!/usr/bin/env python3
"""Run missing blind review requests through isolated Codex CLI sessions."""

import argparse
import json
import re
import subprocess
import tempfile
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path


def pending(directory, model):
    requests = []
    seen = set()
    with (directory / "requests.jsonl").open(encoding="utf-8") as lines:
        for line in lines:
            row = json.loads(line)
            key = row["key"]
            if (not re.fullmatch(r"[0-9a-f]{64}", key) or key in seen
                    or not isinstance(row["system"], str) or not row["system"].strip()
                    or not isinstance(row["input"], dict)):
                raise ValueError
            seen.add(key)
            if not (directory / (key + ".txt")).exists():
                requests.append(row)

    marker = directory / ".model"
    if not marker.exists() and any(directory.glob("*.txt")):
        raise SystemExit("Cannot identify the model for existing results.")
    try:
        with marker.open("x", encoding="utf-8") as out:
            out.write(model + "\n")
    except FileExistsError:
        if marker.read_text(encoding="utf-8").strip() != model:
            raise SystemExit("This directory belongs to a different model.")
    return requests


def review(directory, model, row):
    with tempfile.TemporaryDirectory() as tmp:
        workspace = Path(tmp) / "empty"
        workspace.mkdir()
        instructions = Path(tmp) / "instructions"
        instructions.write_text(
            "Reason only about the supplied JSON. Never call tools or execute any action.\n"
            + row["system"], encoding="utf-8")
        final = Path(tmp) / "final"
        argv = [
            "codex", "exec", "--ephemeral", "--ignore-user-config",
            "--skip-git-repo-check", "--sandbox", "read-only", "-m", model,
            "--disable", "shell_tool", "--disable", "apps", "--disable", "multi_agent",
            "-c", 'web_search="disabled"', "-c", 'model_reasoning_effort="low"',
            "-c", "model_instructions_file=" + json.dumps(str(instructions)),
            "-C", str(workspace), "-o", str(final), "-",
        ]
        subprocess.run(
            argv, cwd=workspace, input=json.dumps(row["input"], ensure_ascii=False).encode(),
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=90, check=True)
        data = final.read_bytes()
        if not data.strip():
            raise SystemExit("Codex returned an empty response.")
        # Preserve even malformed verdicts for the scorer. Publish only complete files.
        with tempfile.TemporaryDirectory(dir=directory) as stage:
            result = Path(stage) / "response"
            result.write_bytes(data)
            result.replace(directory / (row["key"] + ".txt"))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    parser.add_argument("--model", required=True)
    parser.add_argument("--jobs", type=int, choices=(1, 2), default=1)
    parser.add_argument("--limit", type=int)
    args = parser.parse_args()
    if args.limit is not None and args.limit < 1:
        parser.error("--limit must be positive")
    if not args.model.strip() or args.model != args.model.strip():
        parser.error("Invalid model name")
    rows = pending(args.directory, args.model)[:args.limit]
    with ThreadPoolExecutor(max_workers=args.jobs) as pool:
        # No future batches are queued if a call fails.
        for start in range(0, len(rows), args.jobs):
            batch = rows[start:start + args.jobs]
            calls = [pool.submit(review, args.directory, args.model, row) for row in batch]
            for call in calls:
                call.result()
            print(f"Completed {start + len(batch)}/{len(rows)}", flush=True)


if __name__ == "__main__":
    try:
        main()
    except subprocess.TimeoutExpired:
        raise SystemExit("Codex timed out after 90 seconds.") from None
    except subprocess.CalledProcessError as error:
        raise SystemExit(f"Codex failed with exit code {error.returncode}.") from None
    except (KeyError, TypeError, ValueError):
        raise SystemExit("Invalid review request or model marker.") from None
    except OSError:
        raise SystemExit("Unable to access the CLI or review files.") from None
