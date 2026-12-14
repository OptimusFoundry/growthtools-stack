"""Which Go services the product has, and where each keeps its tests, test env and stubs. Stdlib only.

The product declares its services in .harness/config.json, as `vars.go_services`: their names,
separated by spaces ("core edge"). A service is a directory services/<name>/ that holds a
go.mod. The declaration and the go.mod directories must agree: a declared name without a go.mod,
or a go.mod directory that is not declared, is a layout error. Every tool that reads the layout
stops on it, with a message that names the fix.

A service keeps its integration tests under services/<name>/tests/ and its test env in
services/<name>/env.test. It owns a store when one of STORE_DIRS exists below its root:
internal/infra/store/ or internal/store/. Store tests need the test database and skip under -short. It has prebuilt integration stubs when
services/<name>/tests/testenv/cmd/buildstubs exists.

scripts/check, scripts/pattern-lint and scripts/ci/integration-test-* read the layout only
from here, so they agree on which directories hold integration tests. Paths are repo-relative
with `/` separators. `repo` is the checkout root.
"""

from __future__ import annotations

import functools
import json
import os
from dataclasses import dataclass

SERVICES_DIR = "services"
CONFIG = ".harness/config.json"
CONFIG_VAR = "go_services"
STUB_BUILDER = "tests/testenv/cmd/buildstubs"
# Service-relative store package dirs, in the order tools look for them.
STORE_DIRS = ("internal/infra/store", "internal/store")


def store_dirs(repo: str, name: str) -> list[str]:
    """The STORE_DIRS that exist under services/<name>/, service-relative."""
    return [d for d in STORE_DIRS if os.path.isdir(os.path.join(repo, SERVICES_DIR, name, d))]


class LayoutError(Exception):
    """The declared services and the services/*/go.mod directories disagree."""

    def __init__(self, problems: list[str]):
        super().__init__("\n".join(problems))
        self.problems = problems


@dataclass(frozen=True)
class Service:
    name: str

    @property
    def root(self) -> str:
        return f"{SERVICES_DIR}/{self.name}"

    @property
    def tests(self) -> str:
        return f"{self.root}/tests"

    @property
    def env_file(self) -> str:
        return f"{self.root}/env.test"

    @property
    def store(self) -> str:
        return f"{self.root}/internal/infra/store"

    def has_stubs(self, repo: str) -> bool:
        return os.path.isdir(os.path.join(repo, self.root, STUB_BUILDER))


def config_var(repo: str, name: str) -> str | None:
    """vars.<name> in the product's config, or None when the config or the var is missing or no string."""
    try:
        with open(os.path.join(repo, CONFIG), encoding="utf-8") as f:
            value = json.load(f).get("vars", {}).get(name)
    except (OSError, ValueError, AttributeError):
        return None
    return value if isinstance(value, str) else None


def declared(repo: str) -> list[str] | None:
    """The names in vars.go_services, or None when the config or the var is missing."""
    value = config_var(repo, CONFIG_VAR)
    return None if value is None else value.split()


def discovered(repo: str) -> list[str]:
    """Every services/<name>/ that holds a go.mod, sorted."""
    try:
        names = os.listdir(os.path.join(repo, SERVICES_DIR))
    except OSError:
        return []
    return sorted(n for n in names if os.path.isfile(os.path.join(repo, SERVICES_DIR, n, "go.mod")))


def problems(repo: str) -> list[str]:
    """Each way the declaration and the go.mod directories disagree; empty when they agree."""
    names = declared(repo)
    found = discovered(repo)
    if names is None:
        if not found:
            return []
        return [f"{CONFIG} declares no Go services; set vars.{CONFIG_VAR} to \"{' '.join(found)}\""]
    out = [f"vars.{CONFIG_VAR} in {CONFIG} lists {n}, but {SERVICES_DIR}/{n}/go.mod does not exist; "
           f"remove {n} from it or add the go.mod" for n in names if n not in found]
    out += [f"{SERVICES_DIR}/{n} has a go.mod, but vars.{CONFIG_VAR} in {CONFIG} does not list it; add {n} to it"
            for n in found if n not in names]
    return out


@functools.cache
def services(repo: str) -> tuple[Service, ...]:
    """The product's services, in declaration order. Raises LayoutError when the layout disagrees."""
    bad = problems(repo)
    if bad:
        raise LayoutError(bad)
    return tuple(Service(n) for n in (declared(repo) or []))


def service_of(repo: str, rel: str) -> Service | None:
    """The service that holds rel, or None when rel is outside every service."""
    rel = rel.replace(os.sep, "/").strip("/")
    for svc in services(repo):
        if rel == svc.root or rel.startswith(svc.root + "/"):
            return svc
    return None


def in_tests(repo: str, rel: str) -> bool:
    """rel is a service's tests/ directory or anything below it."""
    svc = service_of(repo, rel)
    rel = rel.replace(os.sep, "/").strip("/")
    return svc is not None and (rel == svc.tests or rel.startswith(svc.tests + "/"))


def under_tests(repo: str, rel: str) -> bool:
    """rel is strictly below a service's tests/ directory: a tests/<domain> package or deeper."""
    svc = service_of(repo, rel)
    return svc is not None and rel.replace(os.sep, "/").strip("/").startswith(svc.tests + "/")
