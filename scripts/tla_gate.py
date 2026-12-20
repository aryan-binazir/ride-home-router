#!/usr/bin/env python3
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.request
from verification_mutations import load_cases, mutate
from verification_context import git, Snapshot, SignalInterrupted, concurrent_checks, digest, install_signal_handlers, run_command

ROOT = Path(__file__).resolve().parents[1]
DIR = ROOT / 'verification/tla'
MANIFEST = DIR / 'checks.json'
SHA = '936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88'
HEADERS = set('CONSTANT CONSTANTS INIT NEXT SPECIFICATION INVARIANT INVARIANTS PROPERTY PROPERTIES CONSTRAINT CONSTRAINTS ACTION_CONSTRAINT ACTION_CONSTRAINTS VIEW SYMMETRY CHECK_DEADLOCK ALIAS POSTCONDITION'.split())


def describe(path):
    raw = path.read_text()
    clean = re.sub(r'\(\*.*?\*\)', '', raw, flags=re.S)
    clean = re.sub(r'\\\*[^\n]*', '', clean)
    tokens = re.findall(r'[A-Za-z_][A-Za-z_0-9]*|\S', clean)
    properties = {'invariant': [], 'property': []}
    section = None
    for token in tokens:
        if token in HEADERS:
            section = {'INVARIANT': 'invariant', 'INVARIANTS': 'invariant', 'PROPERTY': 'property', 'PROPERTIES': 'property'}.get(token)
        elif section:
            if not re.fullmatch(r'[A-Za-z_][A-Za-z_0-9]*', token):
                raise ValueError(f'{path}: unsupported property expression')
            properties[section].append(token)
    if not any(properties.values()):
        raise ValueError(f'{path}: no properties')
    expects = re.findall(r'^\s*\\\* expect: (?:(invariant|property) )?(\w+)\s*$', raw, re.M)
    mutation = path.parent.name == 'mutations'
    if len(expects) != int(mutation):
        raise ValueError(f'{path}: expected exactly {int(mutation)} expectation comments')
    expected = {'kind': expects[0][0] or 'invariant', 'name': expects[0][1]} if mutation else None
    if expected and (properties[expected['kind']] != [expected['name']] or properties['property' if expected['kind'] == 'invariant' else 'invariant']):
        raise ValueError(f'{path}: negative check must isolate expected property')
    return {'sha256': digest(path), 'spec': path.name.split('.')[0] + '.tla', 'properties': properties, 'expected': expected}


def inventory():
    return {str(p.relative_to(DIR)): describe(p) for p in sorted(DIR.rglob('*.cfg'))}


def classify(code, output, expected):
    errors = re.findall(r'^Error: (.*)$', output, re.M)
    finished = re.findall(r'^Finished in .+', output, re.M)
    counts = re.findall(r'([\d,]+) states generated, ([\d,]+) distinct states found, ([\d,]+) states left on queue\.', output)
    summaries = re.findall(r'^[\d,]+ states generated, [\d,]+ distinct states found, [\d,]+ states left on queue\.', output, re.M)
    if not output.endswith('\n') or len(finished) != 1 or len(summaries) != 1 or not counts or int(counts[-1][1].replace(',', '')) <= 0:
        return False
    if expected is None:
        return code == 0 and not errors and int(counts[-1][2].replace(',', '')) == 0 and output.count('Model checking completed. No error has been found.') == 1
    if 'Model checking completed. No error has been found.' in output:
        return False
    if expected['kind'] == 'invariant':
        return code == 12 and errors == [f"Invariant {expected['name']} is violated.", 'The behavior up to this point is:']
    return code == 13 and errors == ['Temporal properties were violated.', 'The following behavior constitutes a counter-example:']


def specs():
    return {str(p.relative_to(DIR)): digest(p) for p in sorted(DIR.rglob("*.tla"))}


def covered_sources():
    inventory = "verification/code-mutations.json"
    paths = {inventory}
    for case in load_cases(ROOT / inventory):
        paths.add(case["source"])
        mutate(case, (ROOT / case["source"]).read_text())
        test = case["test"].split("/")[0]
        matches = [p for p in (ROOT / case["package"]).glob("*_test.go")
                   if re.search(rf"(?m)^func\s+{re.escape(test)}\s*\(", p.read_text())]
        if len(matches) != 1:
            raise ValueError(f"{case['name']}: expected one replay for {test}")
        paths.add(str(matches[0].relative_to(ROOT)))
    writer = re.compile(r'\b(?:import_jobs|import_rows|workflow_sessions|route_session_id|purge_expired_map_data|'
                        r'(?:insert\s+into|update|delete\s+from)\s+(?:"?\w+"?\s*\.\s*)?"?events)\b', re.I)
    for name in git(ROOT, "ls-files", "-coz", "--exclude-standard", "--", "*.go", "*.sql", ":!*_test.go").split("\0"):
        if not name or not (ROOT / name).is_file():
            continue
        if (name in {"internal/handlers/events.go", "internal/importer/store.go", "internal/routing/assignment_search.go"}
                or name.startswith(("internal/routing/balanced_", "internal/routesession/", "migrations/")) or writer.search((ROOT / name).read_text())):
            paths.add(name)
    return {name: digest(ROOT / name) for name in sorted(paths)}


def main():
    install_signal_handlers()
    if len(sys.argv) > 2:
        raise ValueError("usage: tla.sh [name-filter | --drift-only | --refresh-manifest]")
    selected = sys.argv[1] if len(sys.argv) == 2 else ""
    if selected != "--refresh-manifest":
        untracked = git(ROOT, "ls-files", "-oz", "--exclude-standard", "--", "*.go", "*.sql").split("\0")
        extra = [*DIR.rglob("*.tla"), *DIR.rglob("*.cfg"), MANIFEST, Path(__file__)]
        extra.extend(ROOT / name for name in untracked if name)
        snapshot = Snapshot(ROOT, partial=bool(selected), extra=extra)
    checks = inventory()
    inputs = {"checks": checks, "specs": specs(), "sources": covered_sources()}
    if not checks or not inputs["specs"] or any(c["spec"] not in inputs["specs"] for c in checks.values()):
        raise ValueError("empty inventory or missing spec")
    if selected == "--refresh-manifest":
        MANIFEST.write_text(json.dumps({"review": "Refresh only after reviewing model/source fidelity, guards, bounds and property coverage. Receipts are never cached proof.", **inputs}, indent=2) + "\n")
        print(f"refreshed {len(checks)} configs and {len(inputs['specs'])} specs; source fidelity review required")
        return 0
    manifest = json.loads(MANIFEST.read_text())
    mismatches = []
    for key, current in inputs.items():
        pinned = manifest.get(key, {})
        mismatches.extend(name for name in sorted(current.keys() | pinned.keys()) if current.get(name) != pinned.get(name))
    if mismatches:
        raise ValueError("inventory/content differs from checks.json: " + ", ".join(mismatches) + "; review fidelity before refreshing manifest")
    if selected == "--drift-only":
        print(f"TLA+ drift checked {len(checks)} configs and {len(inputs['sources'])} sources without TLC")
        return int(not snapshot.finish())
    names = [n for n in checks if selected in Path(n).name]
    if not names:
        raise ValueError("no matching configs")
    jar = Path(os.environ.get("TLA2TOOLS", str(Path(os.environ.get("XDG_CACHE_HOME", Path.home() / ".cache")) / "ride-home-router/tla2tools-1.7.4.jar")))
    if not jar.exists():
        jar.parent.mkdir(parents=True, exist_ok=True)
        with tempfile.NamedTemporaryFile(dir=jar.parent, delete=False) as tmp:
            download = Path(tmp.name)
        try:
            with urllib.request.urlopen("https://github.com/tlaplus/tlaplus/releases/download/v1.7.4/tla2tools.jar", timeout=30) as response, download.open("wb") as target:
                shutil.copyfileobj(response, target)
            if digest(download) != SHA:
                raise ValueError("download checksum mismatch")
            download.replace(jar)
        finally:
            download.unlink(missing_ok=True)
    if digest(jar) != SHA:
        raise ValueError("jar checksum mismatch")
    java = os.environ.get("JAVA")
    if not java and shutil.which("java"):
        if subprocess.run(["java", "-version"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=10).returncode == 0:
            java = shutil.which("java")
    if not java:
        java = subprocess.check_output(["mise", "which", "java", "--tool", "java@temurin-25"], text=True).strip()
    workers = int(os.environ.get("TLA_WORKERS", "2"))
    heap = int(os.environ.get("TLA_HEAP_MB", "2048"))
    timeout = float(os.environ.get("TLA_TIMEOUT_SECONDS", "900"))
    jobs = int(os.environ.get("TLA_JOBS", "4"))
    if not (1 <= workers <= 4 and 128 <= heap <= 8192 and 0 < timeout <= 3600):
        raise ValueError("limits: workers 1..4, heap 128..8192 MB, timeout >0..3600 seconds")
    if not 1 <= jobs <= 4 or jobs * heap > 8192:
        raise ValueError("limits: jobs 1..4, total Java heap <=8192 MB")
    logs = ROOT / "_scratch/tla"
    logs.mkdir(parents=True, exist_ok=True)
    run = Path(tempfile.mkdtemp(prefix="run-", dir=logs))
    java_path = Path(shutil.which(java) or java).resolve()
    receipt = snapshot.receipt
    receipt["runtime"] = {"java": str(java_path), "java_sha256": digest(java_path), "jar_sha256": SHA, "workers": workers, "heap_mb": heap, "timeout_seconds": timeout, "jobs": jobs}
    receipt["checks"] = []
    receipt["complete"] = False
    (run / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")
    print(f'{"PARTIAL developer run" if selected else "FULL gate"} at {snapshot.head}; logs: {run}', flush=True)

    def check(name, cancelled):
        log = run / (name.replace("/", "__") + ".log")
        start = time.monotonic()
        code = -1
        try:
            with tempfile.TemporaryDirectory(prefix="task-", dir=run) as temporary, log.open("w") as stream:
                command = [java, f"-Xmx{heap}m", "-XX:+UseParallelGC", f"-XX:ActiveProcessorCount={workers}", f"-Djava.io.tmpdir={temporary}", "-cp", str(jar.resolve()), "tlc2.TLC", "-workers", str(workers), "-cleanup", "-metadir", str(Path(temporary) / "states"), "-config", name, checks[name]["spec"]]
                code = run_command(command, cwd=DIR, stdout=stream, timeout=timeout, cancelled=cancelled)
            ok = classify(code, log.read_text(), checks[name]["expected"])
        except (OSError, ValueError, subprocess.SubprocessError) as error:
            if isinstance(error, subprocess.TimeoutExpired):
                code = -9
            ok = False
            with log.open("a") as stream:
                stream.write(f"\nRunner failure: {error}\n")
        return {"config": name, "exit": code, "ok": ok, "seconds": round(time.monotonic() - start, 3), "log": str(log)}

    try:
        with concurrent_checks(names, check, jobs) as results:
            for result in results:
                receipt["checks"].append(result)
                print(f'{"ok" if result["ok"] else "FAIL"} {result["config"]} (exit {result["exit"]})', flush=True)
                if not result["ok"]:
                    print("\n".join(Path(result["log"]).read_text(errors="replace").splitlines()[-15:]))
    finally:
        unchanged = snapshot.finish()
        receipt["complete"] = len(receipt["checks"]) == len(names)
        receipt["tools_unchanged"] = digest(java_path) == receipt["runtime"]["java_sha256"] and digest(jar) == SHA
        if not receipt["tools_unchanged"]:
            print("verification invalidated: tool binary changed", file=sys.stderr)
        (run / "receipt.json").write_text(json.dumps(receipt, indent=2) + "\n")
    return int(not unchanged or not receipt["tools_unchanged"] or not receipt["complete"] or not all(c["ok"] for c in receipt["checks"]))


if __name__ == "__main__":
    try:
        sys.exit(main())
    except SignalInterrupted as error:
        print(f"tla gate: {error}", file=sys.stderr)
        sys.exit(128 + error.signum)
    except (ValueError, OSError, subprocess.SubprocessError, KeyboardInterrupt) as error:
        print(f"tla gate: {error}", file=sys.stderr)
        sys.exit(130 if isinstance(error, KeyboardInterrupt) else 1)
