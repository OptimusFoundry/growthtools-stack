#!/usr/bin/env python3
"""Which Go packages this branch's changes reach. Stdlib only; a library and a CLI.

    scripts/lib/affected.py [--base REF] [--json]
    scripts/lib/affected.py [--base REF] --service SVC

The changed files are the ones committed since `git merge-base HEAD REF` (default origin/main),
plus staged, unstaged and untracked files. The Go modules are every go.mod directory under
platform/, contracts/ and services/*, plus each `use` of go.work.

`go list` runs in each module, once plain and once with -tags=integration, and gives each
package's imports. A package is affected when:

- one of its non-test .go files or embedded files changed, or it imports an affected package
  (the transitive closure over production imports, across modules); or
- one of its _test.go or testdata files changed, or its tests import an affected package.

Output, per affected module: `unit_pkgs`, the affected packages outside a service's tests/, as
module-relative `./dir` patterns. Per service: `integ_pkgs`, the tests/ packages to run, and
`store_pkgs`, the store packages to run.

A tests/ package boots the whole app, so the closure would pick every one. Instead a tests/<x>
package is picked when a file in it changed, when it directly imports a changed package, or when
one of its path segments equals a path segment below internal/ of a changed package in that
service. Test files directly in tests/ name no domain, so a changed package below internal/ always
picks that package. A changed non-test file in tests/ or under it (a shared helper such as testenv)
picks every tests/ package of that service.

`store_pkgs` lists the affected packages under the service's store dirs (internal/infra/store/ or
internal/store/, see services.STORE_DIRS). Store tests skip under -short, so scripts/gate --integ
runs these packages without it. A full service lists `./<store dir>/...` for each store dir.

Some changes make a whole module "full" (`./...`, every tests/ package and every store package):
- go.mod or go.sum: that module, and its packages count as changed.
- go.work or go.work.sum: every module.
- database/migrations/: for the tables that the changed migrations touch, the owning service
  (from database/owners.yml) and every store-owning service whose store code names the table,
  because other services read a table that they do not own. Every service that owns a store is
  full when owners.yml is absent or a migration touches an unmapped table (services.STORE_DIRS).
When git or go cannot answer, every module is full: an unknown answer must not read as "nothing".

--service SVC prints one GITHUB_OUTPUT line, `affected=true` or `affected=false`, and exits 0.
It is true when a file other than a *.md under services/SVC/ changed, when database/ changed and
SVC owns a store, when a package in services/SVC is affected, or when GITHUB_EVENT_NAME is
workflow_dispatch. Every fallback note goes to stderr, so a shallow CI checkout that cannot reach the
base (fetch-depth too small) says why it answered true.

Exit 0, or 2 on a usage error.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass, field

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import gitutil  # noqa: E402
from services import store_dirs  # noqa: E402

SERVICES_DIR = "services"
MODULE_ROOTS = ("platform", "contracts")
MIGRATIONS = "database/migrations/"
OWNERS_FILE = "database/owners.yml"
SQL_BLOCK_COMMENT_RE = re.compile(r"/\*.*?\*/", re.S)
SQL_LINE_COMMENT_RE = re.compile(r"--[^\n]*")
# A foreign key action, such as ON UPDATE CASCADE, is not a statement on a table.
SQL_FK_ACTION_RE = re.compile(r"\bON\s+(?:UPDATE|DELETE)\b", re.I)
SQL_TABLE_RE = re.compile(
    r"""(?ix)
    \b(?:
        (?:CREATE|ALTER|DROP)\s+TABLE\s+(?:IF\s+(?:NOT\s+)?EXISTS\s+)?(?:ONLY\s+)?
      | CREATE\s+(?:UNIQUE\s+)?INDEX\s+(?:CONCURRENTLY\s+)?(?:IF\s+NOT\s+EXISTS\s+)?(?:"[^"]+"|\S+)\s+ON\s+(?:ONLY\s+)?
      | TRUNCATE\s+(?:TABLE\s+)?(?:ONLY\s+)?
      | COMMENT\s+ON\s+TABLE\s+
      | INSERT\s+INTO\s+
      | UPDATE\s+(?:ONLY\s+)?
      | DELETE\s+FROM\s+(?:ONLY\s+)?
    )
    (?:(?:"[^"]+"|[a-zA-Z_][\w$]*)\.)?
    (?:"([^"]+)"|([a-zA-Z_][\w$]*))
    """
)
GO_LIST_TIMEOUT_S = 300
SKIP_DIRS = {"testdata", "vendor", "node_modules", ".git"}
# Tab-separated, so a directory with a space in it still parses.
LIST_FORMAT = "\t".join([
    "{{.ImportPath}}",
    "{{.Dir}}",
    "{{join .Imports \" \"}}",
    "{{join .TestImports \" \"}} {{join .XTestImports \" \"}}",
    "{{join .EmbedFiles \" \"}} {{join .TestEmbedFiles \" \"}} {{join .XTestEmbedFiles \" \"}}",
    "{{if .GoFiles}}1{{else}}0{{end}}",
    "{{if or .TestGoFiles .XTestGoFiles}}1{{else}}0{{end}}",
])


@dataclass
class Package:
    import_path: str
    rel: str  # repo-relative directory
    module: str  # repo-relative module directory
    imports: set[str] = field(default_factory=set)
    test_imports: set[str] = field(default_factory=set)
    embeds: set[str] = field(default_factory=set)  # repo-relative files
    has_go: bool = False
    has_tests: bool = False


@dataclass
class Result:
    base: str
    changed_files: list[str]
    modules: list[str]  # every module found
    affected_modules: list[str]
    full_modules: list[str]
    unit_pkgs: dict[str, list[str]]  # module -> ["./dir", ...]
    integ_pkgs: dict[str, list[str]]  # service name -> ["./tests/x", ...], relative to services/<svc>
    store_pkgs: dict[str, list[str]]  # service name -> ["./internal/infra/store", ...], relative to services/<svc>
    services: list[str]
    affected_services: list[str]
    notes: list[str] = field(default_factory=list)

    def as_json(self) -> dict:
        return {
            "base": self.base,
            "changed_files": self.changed_files,
            "affected_modules": self.affected_modules,
            "full_modules": self.full_modules,
            "unit_pkgs": self.unit_pkgs,
            "integ_pkgs": self.integ_pkgs,
            "store_pkgs": self.store_pkgs,
            "affected_services": self.affected_services,
            "notes": self.notes,
        }


def norm(p: str) -> str:
    return p.replace(os.sep, "/").strip("/")


def under(rel: str, d: str) -> bool:
    return d == "" or rel == d or rel.startswith(d + "/")


def find_modules(root: str) -> list[str]:
    """Repo-relative module directories: go.mod dirs under platform/, contracts/, services/*,
    plus go.work's `use` entries."""
    found: set[str] = set()
    for top in MODULE_ROOTS:
        base = os.path.join(root, top)
        for d, dirs, files in os.walk(base):
            dirs[:] = [x for x in dirs if x not in SKIP_DIRS and not x.startswith(".")]
            if "go.mod" in files:
                found.add(norm(os.path.relpath(d, root)))
    try:
        for name in os.listdir(os.path.join(root, SERVICES_DIR)):
            if os.path.isfile(os.path.join(root, SERVICES_DIR, name, "go.mod")):
                found.add(f"{SERVICES_DIR}/{name}")
    except OSError:
        pass
    try:
        with open(os.path.join(root, "go.work"), encoding="utf-8") as f:
            text = re.sub(r"//.*", "", f.read())
        uses = re.findall(r"^\s*use\s+(\S+)\s*$", text, re.M)
        for block in re.findall(r"^\s*use\s*\(([^)]*)\)", text, re.M):
            uses += block.split()
        for u in uses:
            rel = norm(os.path.normpath(u.strip('"')))
            if rel not in ("", ".") and os.path.isfile(os.path.join(root, rel, "go.mod")):
                found.add(rel)
    except OSError:
        pass
    return sorted(found)


def service_names(modules: list[str]) -> list[str]:
    return [m.split("/", 1)[1] for m in modules if m.startswith(SERVICES_DIR + "/") and m.count("/") == 1]


def module_of(rel: str, modules: list[str]) -> str | None:
    best = None
    for m in modules:
        if under(rel, m) and (best is None or len(m) > len(best)):
            best = m
    return best


def module_path(root: str, module: str) -> str:
    try:
        with open(os.path.join(root, module, "go.mod"), encoding="utf-8") as f:
            for line in f:
                m = re.match(r"^\s*module\s+(\S+)", line)
                if m:
                    return m.group(1).strip('"')
    except OSError:
        pass
    return module


def changed(root: str, base: str | None) -> tuple[str, list[str] | None]:
    """(base sha, changed files incl. deleted and untracked); files None when git cannot answer."""
    ref = base or "origin/main"
    merge_base = gitutil.git_lines(root, "merge-base", "HEAD", ref)
    if merge_base:
        sha = merge_base[0]
    elif base is None:
        sha = "HEAD"  # no origin/main: only the working tree counts, as scripts/check does
    else:
        return ref, None
    committed = gitutil.git_lines(root, "diff", "--name-only", sha)
    untracked = gitutil.git_lines(root, "ls-files", "--others", "--exclude-standard")
    if committed is None or untracked is None:
        return sha, None
    return sha, sorted(set(committed) | set(untracked))


def go_list(root: str, module: str, tags: list[str]) -> tuple[list[str], str | None]:
    cmd = ["go", "list", "-e", *tags, "-f", LIST_FORMAT, "./..."]
    try:
        p = subprocess.run(cmd, cwd=os.path.join(root, module), capture_output=True, text=True,
                           timeout=GO_LIST_TIMEOUT_S)
    except FileNotFoundError:
        return [], "go is not installed"
    except subprocess.TimeoutExpired:
        return [], f"`go list` in {module} timed out"
    if p.returncode != 0:
        return [], f"`go list` in {module} failed: {(p.stderr or p.stdout).strip()[:300]}"
    return p.stdout.splitlines(), None


def load_packages(root: str, modules: list[str]) -> tuple[dict[str, Package], list[str]]:
    jobs = [(m, tags) for m in modules for tags in ([], ["-tags=integration"])]
    with ThreadPoolExecutor(max_workers=min(8, max(1, len(jobs)))) as pool:
        outputs = list(pool.map(lambda j: (j[0], go_list(root, j[0], j[1])), jobs))
    pkgs: dict[str, Package] = {}
    errors = []
    real_root = os.path.realpath(root)
    for module, (lines, err) in outputs:
        if err:
            errors.append(err)
            continue
        for line in lines:
            parts = line.split("\t")
            if len(parts) != 7:
                continue
            ipath, d, imports, test_imports, embeds, has_go, has_tests = parts
            rel = norm(os.path.relpath(os.path.realpath(d), real_root))
            pkg = pkgs.setdefault(ipath, Package(ipath, rel, module))
            pkg.imports |= set(imports.split())
            pkg.test_imports |= set(test_imports.split())
            pkg.embeds |= {norm(f"{rel}/{e}") for e in embeds.split()}
            pkg.has_go = pkg.has_go or has_go == "1"
            pkg.has_tests = pkg.has_tests or has_tests == "1"
    return pkgs, sorted(set(errors))


def is_tests_rel(rel: str) -> str | None:
    """The service name when rel is services/<svc>/tests or a directory under it, else None."""
    parts = rel.split("/")
    if len(parts) >= 3 and parts[0] == SERVICES_DIR and parts[2] == "tests":
        return parts[1]
    return None


def load_table_owners(root: str) -> dict[str, str]:
    """Parse `tables:` from database/owners.yml into {table_name: service_name}."""
    path = os.path.join(root, OWNERS_FILE)
    if not os.path.isfile(path):
        return {}
    owners: dict[str, str] = {}
    in_tables = False
    try:
        with open(path, encoding="utf-8") as fh:
            for raw in fh:
                line = raw.split("#", 1)[0].rstrip()
                if not line.strip():
                    continue
                if not raw[0].isspace():
                    in_tables = line.strip() == "tables:"
                    continue
                if in_tables and ":" in line:
                    k, v = line.split(":", 1)
                    table = k.strip().strip("'\"")
                    owner = v.strip().strip("'\"")
                    if table and owner:
                        owners[table] = owner
    except OSError:
        return {}
    return owners


def migration_owners(root: str, mig_files: list[str], store_svcs: list[str]) -> tuple[list[str], list[str] | None]:
    """Return (owning_services, matched_tables) for changed migrations, or (store_svcs, None) on fallback."""
    table_owners = load_table_owners(root)
    if not table_owners:
        return store_svcs, None
    store_set = set(store_svcs)
    matched_svcs: set[str] = set()
    matched_tables: set[str] = set()
    for rel in mig_files:
        path = os.path.join(root, rel)
        if not os.path.isfile(path):
            return store_svcs, None
        try:
            sql = open(path, encoding="utf-8", errors="replace").read()
        except OSError:
            return store_svcs, None
        sql = SQL_LINE_COMMENT_RE.sub("", SQL_BLOCK_COMMENT_RE.sub("", sql))
        sql = SQL_FK_ACTION_RE.sub(" ", sql)
        tables = {m.group(1) or m.group(2) for m in SQL_TABLE_RE.finditer(sql)}
        if not tables:
            return store_svcs, None
        for t in tables:
            owner = table_owners.get(t)
            if not owner or owner not in store_set:
                return store_svcs, None
            matched_svcs.add(owner)
            matched_tables.add(t)
    matched_svcs |= table_readers(root, matched_tables, [s for s in store_svcs if s not in matched_svcs])
    return sorted(matched_svcs), sorted(matched_tables)


def table_readers(root: str, tables: set[str], svcs: list[str]) -> set[str]:
    """The services in `svcs` whose store code names one of `tables` as a whole word.

    owners.yml names the only writer of a table, but another service's store can read it. A
    migration that renames or drops a column breaks that reader too, so its store tests must run.
    """
    if not tables:
        return set()
    word = re.compile(r"\b(?:%s)\b" % "|".join(re.escape(t) for t in sorted(tables)))
    readers = set()
    for svc in svcs:
        for d in store_dirs(root, svc):
            base = os.path.join(root, SERVICES_DIR, svc, d)
            for dirpath, dirnames, filenames in os.walk(base):
                dirnames[:] = [n for n in dirnames if n not in SKIP_DIRS]
                for name in filenames:
                    if not name.endswith(".go"):
                        continue
                    try:
                        with open(os.path.join(dirpath, name), encoding="utf-8", errors="replace") as fh:
                            if word.search(fh.read()):
                                readers.add(svc)
                                break
                    except OSError:
                        readers.add(svc)
                        break
                if svc in readers:
                    break
            if svc in readers:
                break
    return readers


def holds_go(where: str) -> bool:
    """True when the directory itself holds a .go file. `go test` fails on a package without one."""
    try:
        return any(n.endswith(".go") for n in os.listdir(where))
    except OSError:
        return False


def analyse(root: str, base: str | None = None, changed_files: list[str] | None = None) -> Result:
    modules = find_modules(root)
    svcs = service_names(modules)
    if changed_files is not None:
        ref = base or "origin/main"
        merge_base = gitutil.git_lines(root, "merge-base", "HEAD", ref)
        sha = merge_base[0] if merge_base else ("HEAD" if base is None else ref)
        files: list[str] | None = sorted(set(changed_files))
    else:
        sha, files = changed(root, base)
    notes: list[str] = []
    full: set[str] = set()
    if files is None:
        notes.append(f"git could not diff against {base or 'origin/main'}; every module is full")
        full = set(modules)
        files = []
    if any(f in ("go.work", "go.work.sum") for f in files):
        notes.append("go.work changed; every module is full")
        full = set(modules)
    mig_files = [f for f in files if f.startswith(MIGRATIONS)]
    if mig_files:
        store_svcs = [s for s in svcs if owns_store(root, s)]
        owners, tables = migration_owners(root, mig_files, store_svcs)
        if tables is not None:
            notes.append(
                f"database/migrations changed ({', '.join(tables)}); owning and reading store service(s) full ({', '.join(owners) or 'none'})"
            )
        else:
            notes.append(f"database/migrations changed; every service that owns a store is full ({', '.join(owners) or 'none'})")
        full |= {f"{SERVICES_DIR}/{s}" for s in owners}
    gomod_modules = set()
    for f in files:
        if os.path.basename(f) in ("go.mod", "go.sum"):
            m = module_of(os.path.dirname(f), modules)
            if m is not None and os.path.dirname(f) == m:
                gomod_modules.add(m)
                full.add(m)

    pkgs: dict[str, Package] = {}
    if files and set(full) != set(modules):
        pkgs, errors = load_packages(root, modules)
        if errors:
            notes += errors
            notes.append("go list failed; every module is full")
            full = set(modules)
            pkgs = {}

    by_dir = {p.rel: p for p in pkgs.values()}
    prod_changed: set[str] = set()
    test_changed: set[str] = set()
    touched_tests_helper: set[str] = set()  # services with a changed non-test package under tests/
    for f in files:
        if not f.startswith((SERVICES_DIR + "/",) + tuple(r + "/" for r in MODULE_ROOTS)):
            continue
        module = module_of(f, modules)
        if module is None:
            continue
        d = os.path.dirname(f)
        testdata = "/testdata" in "/" + d + "/" or d.endswith("/testdata")
        if testdata:
            d = ("/" + d).split("/testdata")[0].lstrip("/")
        pkg = by_dir.get(d)
        is_embed = any(f in p.embeds for p in pkgs.values())
        if not (f.endswith(".go") or testdata or is_embed):
            continue
        if is_embed and not f.endswith(".go"):
            for p in pkgs.values():
                if f in p.embeds:
                    prod_changed.add(p.import_path)
            continue
        if pkg is None:
            # A deleted or new-but-unparsed package: its import path from the module path.
            sub = d[len(module):].lstrip("/")
            ipath = module_path(root, module) + (f"/{sub}" if sub else "")
            pkg = Package(ipath, d, module, has_go=not f.endswith("_test.go"))
            pkgs.setdefault(ipath, pkg)
            by_dir.setdefault(d, pkg)
        if f.endswith("_test.go") or testdata:
            test_changed.add(pkg.import_path)
        else:
            prod_changed.add(pkg.import_path)
        svc = is_tests_rel(pkg.rel)
        if svc and pkg.has_go and not f.endswith("_test.go") and not testdata:
            touched_tests_helper.add(svc)
    for m in gomod_modules:
        prod_changed |= {p.import_path for p in pkgs.values() if p.module == m}

    # Closure over production imports, then every package whose tests import the closure.
    rev: dict[str, set[str]] = {}
    for p in pkgs.values():
        for imp in p.imports:
            rev.setdefault(imp, set()).add(p.import_path)
    closure = set(prod_changed)
    todo = list(prod_changed)
    while todo:
        for dep in rev.get(todo.pop(), ()):
            if dep not in closure:
                closure.add(dep)
                todo.append(dep)
    affected = closure | test_changed
    affected |= {p.import_path for p in pkgs.values() if p.test_imports & closure}

    unit: dict[str, list[str]] = {}
    for ipath in affected:
        p = pkgs.get(ipath)
        if p is None or is_tests_rel(p.rel) or p.module in full:
            continue
        if not holds_go(os.path.join(root, p.rel)):
            continue  # deleted, also when the directory stays; its importers are in the closure
        sub = p.rel[len(p.module):].lstrip("/")
        unit.setdefault(p.module, []).append(f"./{sub}" if sub else ".")

    all_tests: dict[str, list[Package]] = {}
    for p in pkgs.values():
        svc = is_tests_rel(p.rel)
        if svc and p.has_tests:
            all_tests.setdefault(svc, []).append(p)
    integ: dict[str, list[str]] = {}
    changed_all = prod_changed | test_changed
    for svc in svcs:
        sroot = f"{SERVICES_DIR}/{svc}"
        candidates = all_tests.get(svc, [])
        if sroot in full or svc in touched_tests_helper:
            if os.path.isdir(os.path.join(root, sroot, "tests")):
                integ[svc] = ["./tests/..."]
            continue
        segs: set[str] = set()
        for ipath in changed_all:
            p = pkgs.get(ipath)
            if p and under(p.rel, f"{sroot}/internal"):
                segs |= set(p.rel[len(sroot) + len("/internal/"):].split("/")) - {""}
        picked = []
        for p in candidates:
            # Test files directly in tests/ name no domain, so any changed internal/ package picks them.
            at_root = p.rel == f"{sroot}/tests"
            own = segs if at_root else set(p.rel[len(sroot) + len("/tests/"):].split("/"))
            if (p.import_path in changed_all or (p.imports | p.test_imports) & prod_changed
                    or own & segs):
                picked.append(p)
        if picked:
            integ[svc] = sorted("./" + p.rel[len(sroot):].lstrip("/") for p in picked)

    store: dict[str, list[str]] = {}
    for svc in svcs:
        sroot = f"{SERVICES_DIR}/{svc}"
        dirs = store_dirs(root, svc)
        if not dirs:
            continue
        if sroot in full:
            store[svc] = [f"./{d}/..." for d in dirs]
            continue
        picked = [p for p in unit.get(sroot, []) if any(under(p[2:], d) for d in dirs)]
        if picked:
            store[svc] = sorted(picked)

    for m in full:
        unit.pop(m, None)
    affected_modules = sorted(set(unit) | full | {f"{SERVICES_DIR}/{s}" for s in integ})
    affected_services = [s for s in svcs if f"{SERVICES_DIR}/{s}" in affected_modules]
    return Result(
        base=sha, changed_files=files, modules=modules, affected_modules=affected_modules,
        full_modules=sorted(full), unit_pkgs={m: sorted(v) for m, v in sorted(unit.items())},
        integ_pkgs=dict(sorted(integ.items())), store_pkgs=dict(sorted(store.items())),
        services=svcs, affected_services=affected_services,
        notes=notes,
    )


def owns_store(root: str, svc: str) -> bool:
    return bool(store_dirs(root, svc))


def service_affected(root: str, svc: str, base: str | None) -> bool:
    if os.environ.get("GITHUB_EVENT_NAME") == "workflow_dispatch":
        return True
    _sha, files = changed(root, base)
    if files is None:
        print(f"affected: git could not diff against {base or 'origin/main'}; answering true. "
              "In CI, check the checkout's fetch-depth reaches the base commit.", file=sys.stderr)
        return True
    if any(f.startswith(f"{SERVICES_DIR}/{svc}/") and not f.endswith(".md") for f in files):
        return True
    if owns_store(root, svc) and any(f.startswith("database/") for f in files):
        return True
    res = analyse(root, base)
    for note in res.notes:
        print(f"affected: {note}", file=sys.stderr)
    return f"{SERVICES_DIR}/{svc}" in res.affected_modules


def repo_root() -> str:
    top = gitutil.git_lines(os.getcwd(), "rev-parse", "--show-toplevel")
    return top[0] if top else os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))


def main(argv: list[str]) -> int:
    ap = argparse.ArgumentParser(description="Which Go packages this branch's changes reach.")
    ap.add_argument("--base", help="diff against `git merge-base HEAD BASE` (default origin/main)")
    ap.add_argument("--json", action="store_true", help="print the result as JSON")
    ap.add_argument("--service", help="print affected=true|false for services/SVC")
    args = ap.parse_args(argv)
    root = repo_root()
    if args.service:
        print(f"affected={'true' if service_affected(root, args.service, args.base) else 'false'}")
        return 0
    res = analyse(root, args.base)
    if args.json:
        print(json.dumps(res.as_json(), indent=2))
        return 0
    print(f"base {res.base[:12]}, {len(res.changed_files)} changed file(s)")
    for note in res.notes:
        print(f"note: {note}")
    for m in res.affected_modules:
        if m in res.full_modules:
            print(f"{m}: full (./...)")
        else:
            pkgs = res.unit_pkgs.get(m, [])
            print(f"{m}: {len(pkgs)} package(s) {' '.join(pkgs)}".rstrip())
    for svc, pkgs in res.integ_pkgs.items():
        print(f"integ {svc}: {' '.join(pkgs)}")
    for svc, pkgs in res.store_pkgs.items():
        print(f"store {svc}: {' '.join(pkgs)}")
    if not res.affected_modules:
        print("no Go module affected")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
