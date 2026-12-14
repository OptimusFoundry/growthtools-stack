"""The iOS app of the product: its layout, its compiler flags, its builds and its test results. Stdlib only.

The product declares the app in .harness/config.json, under `vars`:
- ios_project    the Xcode project, for example "ios/Demo.xcodeproj"
- ios_scheme     the scheme, for example "Demo". It is also the app module, and it names the three
                 folders beside the project: Demo/, DemoTests/ and DemoUITests/.
- ios_simulator  the simulator of every test run, for example "iPhone 17 Pro"
- ios_os         the simulator OS, for example "27.3"
- ios_xcode      the Xcode version, for example "27.3". Optional: without it, the selected Xcode runs.

A product with no ios_project and no ios_scheme has no iOS app. A declared app whose project or
folders are missing is a LayoutError, with a message that names the fix.

The app is one Swift module, so `xcodebuild` fails while any lane is half-written. `typecheck`
runs the compiler front end on some files of a target against every other file, and keeps only
the errors of those files. It needs no build and no simulator.

The default isolation and the compilation conditions come from the Xcode project file, because the
app target and the test targets differ. The harness supports Swift 6 language mode only.
"""

from __future__ import annotations

import contextlib
import functools
import glob
import json
import os
import plistlib
import re
import subprocess
import sys
import tempfile
import time
from dataclasses import dataclass, field

try:
    import fcntl
except ImportError:  # not POSIX: no lock
    fcntl = None

import services

PREFIX = "ios/"
LOCK = os.environ.get("IOS_LOCK") or os.path.expanduser("~/.cache/test-stack/ios.lock")
TOOL_TIMEOUT_S = 300
BUILD_TIMEOUT_S = 1800
DIAGNOSTIC = re.compile(r"^(/?[^\s:][^:]*):(\d+):(\d+): (error|warning): (.*)$")
MISSING_MODULE = re.compile(r"no such module '([^']+)'")
STUB = re.compile(r"//\s*STUB\b")
SUITE = re.compile(r"^\s*(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|final|private|fileprivate|internal|nonisolated)\s+)*"
                   r"(?:struct|class|actor|enum|extension)\s+(\w+)")
TEST_FUNC = re.compile(r"\bfunc\s+`?([^`(<]+?)`?\s*[(<]")
SNAPSHOT = re.compile(r"\b(?:import\s+SnapshotTesting|assertSnapshots?|verifySnapshot)\b")
CONDITION = re.compile(r"^\w+$")
XCODES = os.environ.get("IOS_XCODES") or "/Applications/Xcode*.app"


class LayoutError(Exception):
    """The declared app and the files on disk disagree."""


class ToolError(Exception):
    """Xcode or the compiler could not run, so there is no verdict."""


@dataclass(frozen=True)
class App:
    root: str
    project: str
    scheme: str
    simulator: str
    os: str
    xcode: str

    @property
    def base(self) -> str:
        return os.path.dirname(self.project)

    def folder(self, target: str) -> str:
        return f"{self.base}/{target}" if self.base else target

    @property
    def sources(self) -> str:
        return self.folder(self.scheme)

    @property
    def unit(self) -> str:
        return self.scheme + "Tests"

    @property
    def ui(self) -> str:
        return self.scheme + "UITests"

    @property
    def destination(self) -> str:
        return f"platform=iOS Simulator,name={self.simulator},OS={self.os}"

    def target_of(self, rel: str) -> str | None:
        """The target whose folder holds rel, or None."""
        for target in (self.unit, self.ui, self.scheme):
            if rel == self.folder(target) or rel.startswith(self.folder(target) + "/"):
                return target
        return None


def declared(root: str) -> bool:
    return bool(services.config_var(root, "ios_project") or services.config_var(root, "ios_scheme"))


def load(root: str) -> App | None:
    """The declared app, or None when the product has none. Raises LayoutError when disk disagrees."""
    if not declared(root):
        return None
    values = {n: (services.config_var(root, f"ios_{n}") or "").strip().rstrip("/")
              for n in ("project", "scheme", "simulator", "os", "xcode")}
    missing = [f"ios_{n}" for n in ("project", "scheme", "simulator", "os") if not values[n]]
    if missing:
        raise LayoutError(f"{services.CONFIG} must also set vars.{', vars.'.join(missing)}")
    app = App(root=root, **values)
    if not os.path.isfile(os.path.join(root, app.project, "project.pbxproj")):
        raise LayoutError(f"vars.ios_project in {services.CONFIG} is {app.project}, but that Xcode project does not exist")
    for target in (app.scheme, app.unit, app.ui):
        if not os.path.isdir(os.path.join(root, app.folder(target))):
            raise LayoutError(f"vars.ios_scheme in {services.CONFIG} is {app.scheme}, but {app.folder(target)}/ does not exist")
    return app


def swift_files(root: str, rel: str) -> list[str]:
    """Every .swift file of a repo-relative folder, repo-relative and sorted."""
    out = []
    for base, dirs, names in os.walk(os.path.join(root, rel)):
        dirs[:] = sorted(d for d in dirs if not d.startswith("."))
        out += [os.path.relpath(os.path.join(base, n), root).replace(os.sep, "/") for n in names if n.endswith(".swift")]
    return sorted(out)


# ---------- Xcode ----------

def xcode_version(developer_dir: str) -> str:
    """The version of the Xcode that holds developer_dir, for example 27.3; "" when it is not known."""
    try:
        with open(os.path.join(os.path.dirname(developer_dir.rstrip("/")), "version.plist"), "rb") as fh:
            return str(plistlib.load(fh).get("CFBundleShortVersionString", ""))
    except (OSError, ValueError, plistlib.InvalidFileException):
        return ""


def version_matches(have: str, want: str) -> bool:
    return have == want or have.startswith(want + ".") or (want.endswith(".0") and have == want[:-2])


@functools.cache
def selected_xcode() -> str:
    try:
        proc = subprocess.run(["xcode-select", "-p"], capture_output=True, text=True, timeout=30)
    except (OSError, subprocess.SubprocessError) as exc:
        raise ToolError(f"xcode-select did not run: {exc}; iOS checks need a Mac with Xcode") from exc
    if proc.returncode != 0 or not proc.stdout.strip():
        raise ToolError("no Xcode is selected; run `xcode-select -p` to see the reason")
    return proc.stdout.strip()


@functools.cache
def developer_dir(app: App) -> str:
    """The Xcode of ios_xcode: the selected one if it matches, else a match in /Applications."""
    chosen = os.environ.get("DEVELOPER_DIR") or selected_xcode()
    if not app.xcode:
        return chosen
    found = {chosen: xcode_version(chosen)}
    if version_matches(found[chosen], app.xcode):
        return chosen
    for bundle in sorted(glob.glob(XCODES)):
        where = os.path.join(bundle, "Contents", "Developer")
        found[where] = xcode_version(where)
        if version_matches(found[where], app.xcode):
            return where
    have = ", ".join(f"{v or 'unknown'} ({d})" for d, v in found.items())
    raise ToolError(f"vars.ios_xcode in {services.CONFIG} asks for Xcode {app.xcode}; installed: {have}. "
                    f"Install Xcode {app.xcode}, or change vars.ios_xcode")


def tool_env(app: App) -> dict[str, str]:
    return {**os.environ, "DEVELOPER_DIR": developer_dir(app)}


def run(app: App, cmd: list[str], timeout: int = TOOL_TIMEOUT_S) -> tuple[int, str]:
    try:
        proc = subprocess.run(cmd, cwd=app.root, env=tool_env(app), capture_output=True, encoding="utf-8",
                              errors="replace", timeout=timeout)
    except FileNotFoundError as exc:
        raise ToolError(f"{cmd[0]} is not installed; iOS checks need a Mac with Xcode") from exc
    except subprocess.TimeoutExpired as exc:
        raise ToolError(f"{' '.join(cmd[:3])} timed out after {timeout}s") from exc
    return proc.returncode, proc.stdout + proc.stderr


# ---------- build settings ----------

@functools.cache
def build_settings(app: App, target: str) -> dict:
    """The Debug settings that the project file gives a target: the project's, then the target's."""
    code, out = run(app, ["plutil", "-convert", "json", "-o", "-", os.path.join(app.project, "project.pbxproj")])
    try:
        objects = json.loads(out)["objects"] if code == 0 else None
    except (ValueError, KeyError):
        objects = None
    if objects is None:
        raise ToolError(f"cannot read {app.project}/project.pbxproj: {out.strip()[:200]}")

    def debug(list_id: str) -> dict:
        for config in objects.get(list_id, {}).get("buildConfigurations", []):
            if objects.get(config, {}).get("name") == "Debug":
                return objects[config].get("buildSettings", {})
        return {}

    project = next((o for o in objects.values() if o.get("isa") == "PBXProject"), {})
    native = next((o for o in objects.values() if o.get("isa") == "PBXNativeTarget" and o.get("name") == target), None)
    if native is None:
        raise LayoutError(f"{app.project} has no target named {target}; vars.ios_scheme must name the app target")
    return {**debug(project.get("buildConfigurationList", "")), **debug(native.get("buildConfigurationList", ""))}


def compiler_flags(app: App, target: str) -> list[str]:
    settings = build_settings(app, target)
    version = str(settings.get("SWIFT_VERSION", ""))
    if version.split(".")[0] != "6":
        raise LayoutError(f"target {target} of {app.project} has SWIFT_VERSION {version or 'not set'}; "
                          "the harness supports Swift 6 only. Set SWIFT_VERSION to 6.0")
    minimum = settings.get("IPHONEOS_DEPLOYMENT_TARGET")
    if not minimum:
        raise LayoutError(f"target {target} of {app.project} has no IPHONEOS_DEPLOYMENT_TARGET")
    flags = ["-target", f"arm64-apple-ios{minimum}-simulator", "-swift-version", "6"]
    if settings.get("SWIFT_DEFAULT_ACTOR_ISOLATION") == "MainActor":
        flags += ["-default-isolation", "MainActor"]
    for setting, feature in (("SWIFT_UPCOMING_FEATURE_INFER_ISOLATED_CONFORMANCES", "InferIsolatedConformances"),
                             ("SWIFT_UPCOMING_FEATURE_NONISOLATED_NONSENDING_BY_DEFAULT", "NonisolatedNonsendingByDefault")):
        # Both default to SWIFT_APPROACHABLE_CONCURRENCY; the other features of that setting are part of Swift 6.
        if settings.get(setting, settings.get("SWIFT_APPROACHABLE_CONCURRENCY")) == "YES":
            flags += ["-enable-upcoming-feature", feature]
    conditions = settings.get("SWIFT_ACTIVE_COMPILATION_CONDITIONS", "")
    for name in conditions if isinstance(conditions, list) else conditions.split():
        if CONDITION.match(name):
            flags += ["-D", name]
    return flags


# ---------- typecheck ----------

def cache_dir() -> str:
    base = os.environ.get("HARNESS_CACHE_DIR") or os.path.expanduser("~/.cache/harness")
    path = os.path.join(base, "swift-modules")
    os.makedirs(path, exist_ok=True)
    return path


def built_products(app: App) -> list[str]:
    """The Debug products of the last build of this checkout. They hold the package modules, such as
    SnapshotTesting, which a typecheck cannot make."""
    wanted = os.path.realpath(os.path.join(app.root, app.project))
    home = os.environ.get("IOS_DERIVED_DATA") or os.path.expanduser("~/Library/Developer/Xcode/DerivedData")
    for info in glob.glob(os.path.join(home, f"{os.path.basename(app.project)[:-len('.xcodeproj')]}-*", "info.plist")):
        try:
            with open(info, "rb") as fh:
                workspace = plistlib.load(fh).get("WorkspacePath", "")
        except (OSError, ValueError, plistlib.InvalidFileException):
            continue
        products = os.path.join(os.path.dirname(info), "Build", "Products", "Debug-iphonesimulator")
        if os.path.realpath(workspace) == wanted and os.path.isdir(products):
            return [products]
    return []


@functools.cache
def front_end(app: App) -> tuple[str, ...]:
    developer = developer_dir(app)
    code, sdk = run(app, ["xcrun", "--sdk", "iphonesimulator", "--show-sdk-path"])
    if code != 0:
        raise ToolError(f"no iOS simulator SDK: {sdk.strip()[:200]}")
    toolchain = f"{developer}/Toolchains/XcodeDefault.xctoolchain/usr"
    platform = f"{developer}/Platforms/iPhoneOS.platform/Developer/usr"
    # The SwiftUI and Observation macros are plugins of the device platform, also for the simulator.
    return ("xcrun", "swift-frontend", "-sdk", sdk.strip().splitlines()[-1],
            "-module-cache-path", cache_dir(),
            "-plugin-path", f"{toolchain}/lib/swift/host/plugins",
            "-plugin-path", f"{toolchain}/local/lib/swift/host/plugins",
            "-plugin-path", f"{toolchain}/lib/swift/host/plugins/testing",
            "-external-plugin-path", f"{platform}/lib/swift/host/plugins#{platform}/bin/swift-plugin-server")


@dataclass
class Typecheck:
    errors: dict[str, list[str]] = field(default_factory=dict)  # repo-relative file -> error lines
    unresolved: dict[str, str] = field(default_factory=dict)    # file -> package module that is not built


def diagnostics(app: App, out: str) -> dict[str, list[tuple[str, str]]]:
    """repo-relative file -> (location, message) of each error, without duplicates."""
    found: dict[str, list[tuple[str, str]]] = {}
    root = os.path.realpath(app.root)
    for line in out.splitlines():
        m = DIAGNOSTIC.match(line)
        if m and m.group(4) == "error":
            rel = os.path.relpath(os.path.realpath(os.path.join(root, m.group(1))), root).replace(os.sep, "/")
            entry = (f"{rel}:{m.group(2)}:{m.group(3)}", m.group(5))
            if entry not in found.setdefault(rel, []):
                found[rel].append(entry)
    return found


def typecheck_target(app: App, target: str, files: list[str] | None, modules: str | None = None) -> Typecheck:
    """Typecheck `files` (None: all) of a target. Errors in the other files of the target are dropped,
    because another lane may be writing them."""
    everything = swift_files(app.root, app.folder(target))
    mine = everything if files is None else [f for f in everything if f in set(files)]
    result = Typecheck()
    if not mine:
        return result
    cmd = [*front_end(app), "-typecheck", "-module-name", target, *compiler_flags(app, target)]
    if modules:
        cmd += ["-I", modules]  # before the products, which hold the app module of an older build
    for folder in built_products(app):
        cmd += ["-I", folder, "-F", folder]
    if target != app.scheme:
        library = f"{developer_dir(app)}/Platforms/iPhoneSimulator.platform/Developer"
        cmd += ["-F", f"{library}/Library/Frameworks", "-I", f"{library}/usr/lib"]
    chosen = set(mine)
    for f in everything:
        cmd += ["-primary-file", f] if f in chosen and files is not None else [f]
    code, out = run(app, cmd)
    found = diagnostics(app, out)
    for rel in mine:
        for where, message in found.get(rel, []):
            missing = MISSING_MODULE.search(message)
            if missing and missing.group(1) not in (app.scheme, app.unit, app.ui):
                result.unresolved[rel] = missing.group(1)
            else:
                result.errors.setdefault(rel, []).append(f"{where}: {message}")
    for rel in result.unresolved:
        # Without the module, each use of it is an error too. The shared build checks this file.
        result.errors.pop(rel, None)
    if code != 0 and not found:
        raise ToolError("swift-frontend failed with no source error:\n" + "\n".join(out.strip().splitlines()[-15:]))
    return result


def emit_module(app: App, folder: str) -> None:
    """Write the app's .swiftmodule without function bodies, so that test files can import it. A broken
    file of another lane must not stop it."""
    cmd = [*front_end(app), "-emit-module", "-enable-testing", "-experimental-skip-all-function-bodies",
           "-experimental-allow-module-with-compiler-errors", "-module-name", app.scheme,
           *compiler_flags(app, app.scheme), "-o", os.path.join(folder, f"{app.scheme}.swiftmodule")]
    for products in built_products(app):
        cmd += ["-I", products, "-F", products]
    code, out = run(app, cmd + swift_files(app.root, app.sources))
    if not os.path.isfile(os.path.join(folder, f"{app.scheme}.swiftmodule")):
        raise ToolError("cannot emit the app module for the tests:\n" + "\n".join(out.strip().splitlines()[-15:]))


def typecheck(app: App, files: list[str] | None) -> Typecheck:
    """Typecheck repo-relative Swift files across the three targets; None checks the whole app target."""
    if files is None:
        return typecheck_target(app, app.scheme, None)
    total = Typecheck()
    by_target: dict[str, list[str]] = {}
    for f in files:
        target = app.target_of(f)
        if target and f.endswith(".swift"):
            by_target.setdefault(target, []).append(f)
    with tempfile.TemporaryDirectory(prefix="ios-module-") as modules:
        if app.unit in by_target:
            emit_module(app, modules)
        for target, group in by_target.items():
            part = typecheck_target(app, target, group, modules if target == app.unit else None)
            total.errors.update(part.errors)
            total.unresolved.update(part.unresolved)
    return total


# ---------- tests in source ----------

def declared_tests(text: str) -> set[str]:
    """`Suite/test` for each test of a test file. A test has `@Test`, or is an XCTest function: a
    function of a class, or of an extension, whose name starts with `test`. Helpers are not tests."""
    out, suite, kind, marked = set(), None, "", False
    for line in text.splitlines():
        if line.lstrip().startswith("//"):
            continue
        if m := SUITE.match(line):
            suite, marked = m.group(1), False
            kind = re.search(r"\b(class|struct|enum|actor|extension)\b", line).group(1)
        marked = marked or bool(re.search(r"@Test\b", line))
        if suite and (m := TEST_FUNC.search(line)):
            name = m.group(1).strip()
            if marked or (kind in ("class", "extension") and name.startswith("test")):
                out.add(f"{suite}/{name}")
            marked = False
    return out


def suites(text: str) -> list[str]:
    """The suites of a test file that hold a function, in order."""
    out = []
    for line in text.splitlines():
        if (m := SUITE.match(line)) and m.group(1) not in out:
            out.append(m.group(1))
    tests = declared_tests(text)
    return [s for s in out if any(t.startswith(s + "/") for t in tests)]


def is_snapshot(rel: str, text: str) -> bool:
    return rel.endswith("SnapshotTests.swift") or bool(SNAPSHOT.search(text))


def read(app: App, rel: str) -> str:
    try:
        with open(os.path.join(app.root, rel), encoding="utf-8", errors="replace") as fh:
            return fh.read()
    except OSError:
        return ""


# ---------- build and test ----------

@contextlib.contextmanager
def simulator_lock(label: str):
    """One iOS build or test run at a time on this machine."""
    os.makedirs(os.path.dirname(LOCK), exist_ok=True)
    with open(LOCK, "a+", encoding="utf-8") as fh:
        if fcntl:
            try:
                fcntl.flock(fh, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except OSError:
                fh.seek(0)
                print(f"{label}: waiting for another iOS run: {fh.read().strip() or 'unknown'}", file=sys.stderr)
                fcntl.flock(fh, fcntl.LOCK_EX)
        fh.seek(0)
        fh.truncate()
        fh.write(f"{os.getcwd()} (pid {os.getpid()}, since {time.strftime('%H:%M:%S')})\n")
        fh.flush()
        yield


def xcodebuild(app: App, *args: str) -> list[str]:
    # No -derivedDataPath: sourcekit-lsp reads the index of the default folder of this checkout.
    return ["xcodebuild", "-project", app.project, "-scheme", app.scheme, "-destination", app.destination,
            "CODE_SIGNING_ALLOWED=NO", "COMPILATION_CACHE_ENABLE_CACHING=YES", *args]


def build_for_testing(app: App) -> tuple[bool, list[str]]:
    """(passed, error lines)."""
    code, out = run(app, xcodebuild(app, "build-for-testing"), BUILD_TIMEOUT_S)
    if code == 0:
        return True, []
    errors = [f"{where}: {msg}" for entries in diagnostics(app, out).values() for where, msg in entries]
    other = [l.strip() for l in out.splitlines() if re.search(r"\berror: ", l) and not DIAGNOSTIC.match(l)]
    return False, list(dict.fromkeys(errors + other)) or [l for l in out.splitlines() if l.strip()][-20:]


@dataclass
class TestRun:
    passed: set[str] = field(default_factory=set)
    failed: dict[str, list[str]] = field(default_factory=dict)  # Suite/test -> failure messages
    skipped: set[str] = field(default_factory=set)
    problem: str = ""  # why there is no usable result

    @property
    def ran(self) -> set[str]:
        return self.passed | set(self.failed)


def test_name(identifier: str) -> str:
    """`Suite/test(arg:)` or `Suite/test()` -> `Suite/test`."""
    return identifier.split("(", 1)[0].strip("`")


def parse_results(data: dict) -> TestRun:
    """Read the JSON of `xcresulttool get test-results tests`."""
    result = TestRun()

    def messages(node: dict) -> list[str]:
        # The first paragraph says what failed; the snapshot library adds a page of advice after it.
        own = [node.get("name", "").split("\n\n", 1)[0]] if node.get("nodeType") == "Failure Message" else []
        return own + [m for child in node.get("children") or [] for m in messages(child)]

    def walk(node: dict) -> None:
        if node.get("nodeType") == "Test Case":
            name = test_name(node.get("nodeIdentifier") or node.get("name", ""))
            verdict = node.get("result", "")
            if verdict in ("Passed", "Expected Failure"):
                result.passed.add(name)
            elif verdict == "Skipped":
                result.skipped.add(name)
            else:
                result.failed[name] = messages(node) or [f"result: {verdict or 'unknown'}"]
            return
        for child in node.get("children") or []:
            walk(child)

    for node in data.get("testNodes") or []:
        walk(node)
    return result


def run_tests(app: App, only: list[str], timeout: int = BUILD_TIMEOUT_S) -> TestRun:
    """Run `Target` or `Target/Suite` entries of the last build, one simulator, no clones."""
    with tempfile.TemporaryDirectory(prefix="ios-results-") as folder:
        bundle = os.path.join(folder, "run.xcresult")
        args = [f"-only-testing:{o}" for o in only]
        code, out = run(app, xcodebuild(app, "-parallel-testing-enabled", "NO", "-resultBundlePath", bundle,
                                        *args, "test-without-building"), timeout)
        rc, text = run(app, ["xcrun", "xcresulttool", "get", "test-results", "tests", "--path", bundle, "--compact"])
        try:
            result = parse_results(json.loads(text[text.index("{"):])) if rc == 0 else TestRun()
        except ValueError:
            result = TestRun()
        tail = "\n".join([l for l in out.splitlines() if l.strip()][-20:])
        if not result.ran and not result.skipped:
            result.problem = f"no test ran (xcodebuild exit {code}):\n{tail}"
        elif code != 0 and not result.failed and not result.skipped:
            # Skipped tests alone can make xcodebuild exit non-zero. Anything else is not a pass.
            result.problem = f"every reported test passed, but xcodebuild exited {code}:\n{tail}"
        return result
