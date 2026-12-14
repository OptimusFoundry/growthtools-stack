"""Env-file and test-stack-env parsing shared by scripts/check and scripts/gate. Stdlib only."""

from __future__ import annotations

import shlex
import subprocess


def load_env_file(path: str) -> dict[str, str]:
    """KEY=VALUE lines, as `set -a; . ./env.test` would export them: parsed, never sourced.
    Raises OSError when the file cannot be read."""
    env = {}
    with open(path, encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if not line or line.startswith("#") or "=" not in line:
                continue
            key, value = line.split("=", 1)
            env[key.strip()] = value.strip().strip("'\"")
    return env


def parse_env_output(text: str) -> dict[str, str]:
    """`export K=V` lines (shell-quoted, from --export) or plain `K=V` lines."""
    env = {}
    for line in text.splitlines():
        if line.startswith("export "):
            parts = shlex.split(line)
            if len(parts) > 1 and "=" in parts[1]:
                key, value = parts[1].split("=", 1)
                env[key] = value
        elif "=" in line:
            key, value = line.split("=", 1)
            env[key] = value
    return env


def script_env(cmd: list[str], timeout: int = 120) -> tuple[dict[str, str], str]:
    """(parsed stdout, stderr) of an env script; ({}, "") when it fails, so compose defaults apply."""
    try:
        p = subprocess.run(cmd, capture_output=True, text=True, timeout=timeout, check=True)
    except (OSError, subprocess.SubprocessError):
        return {}, ""
    return parse_env_output(p.stdout), p.stderr.strip()
