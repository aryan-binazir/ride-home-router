#!/usr/bin/env python3
import hashlib
import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import time
import unittest

ROOT = Path(__file__).resolve().parents[1]


class GateCLI(unittest.TestCase):
    def setUp(self):
        import tempfile
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        (self.root / 'scripts').mkdir()
        for name in ('tla.sh', 'tla_gate.py', 'verification_context.py', 'verification_mutations.py'):
            shutil.copy(ROOT / 'scripts' / name, self.root / 'scripts' / name)
        jar = self.root / 'pinned-fixture.jar'
        jar.write_bytes(b'test toolchain')
        runner = self.root / 'scripts/tla_gate.py'
        runner.write_text(runner.read_text().replace(
            "SHA = '936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88'",
            f"SHA = '{hashlib.sha256(jar.read_bytes()).hexdigest()}'"))
        self.configs = self.root / 'verification/tla'
        (self.configs / 'mutations').mkdir(parents=True)
        (self.root / 'migrations').mkdir()
        (self.root / 'internal/routesession').mkdir(parents=True)
        (self.root / 'internal/routesession/store.go').write_text('original')
        (self.root / 'guard.go').write_text('guard')
        (self.root / 'guard_test.go').write_text('func TestGuard(t *testing.T) {}')
        (self.root / 'verification/code-mutations.json').write_text(json.dumps([
            dict(name='tiny', source='guard.go', package='.', test='TestGuard', replace=[['guard', 'broken']])]))
        (self.configs / 'Tiny.tla').write_text('---- MODULE Tiny ----\n====\n')
        (self.configs / 'Tiny.cfg').write_text('SPECIFICATION Spec\nINVARIANTS\n Safe\n')
        (self.configs / 'mutations/Tiny.safety.cfg').write_text('\\* expect: invariant Safe\nINVARIANT Safe\n')
        (self.configs / 'mutations/Tiny.live.cfg').write_text('\\* expect: property Live\nPROPERTY\n Live\n')
        (self.root / '.gitignore').write_text('_scratch/\n__pycache__/\n')
        fake = self.root / 'java'
        fake.write_text('''#!/usr/bin/env python3
import os, pathlib, resource, subprocess, sys, time
resource.setrlimit(resource.RLIMIT_CORE,(0,0))
mode=os.environ.get('FAULT', '')
meta=pathlib.Path(sys.argv[sys.argv.index('-metadir')+1]);meta.mkdir(exist_ok=True);(meta/'owned-state').write_bytes(b'synthetic state bytes')
tmp=pathlib.Path(next(a.split('=',1)[1] for a in sys.argv if a.startswith('-Djava.io.tmpdir=')))
with open(pathlib.Path(__file__).parent/'_scratch/paths.jsonl','a') as journal:
 journal.write(__import__('json').dumps([str(meta),str(tmp)])+'\\n')
if mode=='missing-output': sys.exit(0)
if mode=='timeout':
 p=pathlib.Path('_scratch/child-pid');p.parent.mkdir(exist_ok=True);p.write_text(str(os.getpid()));time.sleep(30)
if mode=='change-input': pathlib.Path('Tiny.tla').write_text('changed')
if mode=='change-head': subprocess.run(['git','-c','user.name=Test','-c','user.email=test@example.invalid','-c','commit.gpgsign=false','-c','core.hooksPath=/dev/null','commit','--allow-empty','-qm','changed'],check=True)
cfg=pathlib.Path(sys.argv[sys.argv.index('-config')+1]).name
if mode=='must-fail-passes': cfg='Tiny.cfg'
if 'safety' in cfg:
 print('Error: Invariant '+('Other' if mode=='wrong-reason' else 'Safe')+' is violated.'); print('Error: The behavior up to this point is:'); code=12
elif 'live' in cfg:
 print('Error: '+('Evaluation failed.' if mode=='wrong-reason' else 'Temporal properties were violated.')); print('Error: The following behavior constitutes a counter-example:'); code=13
else:
 print('Model checking completed. No error has been found.'); code=0
if mode!='missing-counts': print('10 states generated, '+('0' if mode=='zero-states' else '8')+' distinct states found, '+('1' if mode=='queued' else '0')+' states left on queue.')
if mode=='extra-error': print('Error: internal error')
if mode!='unfinished': print('Finished in 1s at now')
if mode=='interleaved':
 print('Model checking completed. No error has been found.'); print('10 states generated, 8 distinct states found, 0 states left on queue.'); print('Finished in 1s at now')
if mode=='truncated': print('truncated',end='')
if mode=='garbled': sys.stdout.flush();os.write(1,b'\\xff')
if mode=='oom-kill': sys.stdout.flush();os.kill(os.getpid(),9)
if mode=='jvm-crash': sys.stdout.flush();os.kill(os.getpid(),11)
sys.exit(99 if mode=='exit99' else code)
''')
        fake.chmod(0o755)
        (self.root / '_scratch').mkdir()
        self.env = dict(os.environ, JAVA=str(fake), TLA2TOOLS=str(jar), TLA_TIMEOUT_SECONDS='10', TLA_WORKERS='2', TLA_HEAP_MB='2048', TLA_JOBS='4', GIT_CONFIG_GLOBAL='/dev/null', GIT_CONFIG_NOSYSTEM='1')
        self.git('init', '-q', str(self.root))
        self.assertEqual(self.run_gate('--refresh-manifest').returncode, 0)
        self.commit()

    def git(self, *args):
        return subprocess.run(['git', '-C', str(self.root), '-c', 'user.name=Test', '-c', 'user.email=test@example.invalid', '-c', 'commit.gpgsign=false', '-c', 'core.hooksPath=/dev/null', *args], env=self.env, check=True, stdout=subprocess.DEVNULL)

    def commit(self):
        self.git('add', '.')
        self.git('commit', '--allow-empty', '-qm', 'fixture')

    def run_gate(self, *args, fault='', jobs=4):
        env = dict(self.env, FAULT=fault, TLA_JOBS=str(jobs))
        if fault == 'timeout':
            env['TLA_TIMEOUT_SECONDS'] = '0.1'
        return subprocess.run(['bash', str(self.root / 'scripts/tla.sh'), *args], env=env, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=20)

    def test_drift_only(self):
        java = self.root / 'java'
        java.write_text('#!/bin/sh\ntouch "' + str(self.root / 'spawned') + '"\nexit 1\n')
        result = self.run_gate('--drift-only')
        self.assertEqual(result.returncode, 0, result.stdout)
        for name, change in [('verification/tla/Tiny.tla', 'changed'), ('verification/tla/Tiny.cfg', 'INVARIANT Other'),
                             ('guard.go', 'guard changed'),
                             ('internal/routesession/store.go', 'changed'),
                             ('migrations/drop.sql', 'DROP INDEX events_route_session_id_idx'),
                             ('new.sql', 'UPDATE public.workflow_sessions SET revision=0'),
                             ('schema.sql', 'REFERENCES workflow_sessions ON DELETE CASCADE')]:
            path = self.root / name
            original = path.read_text() if path.exists() else None
            path.write_text(change)
            result = self.run_gate('--drift-only')
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(path.name, result.stdout)
            if original is None:
                path.unlink()
            else:
                path.write_text(original)
        (self.root / 'guard_test.go').write_text('func TestOther(t *testing.T) {}')
        self.assertIn('expected one replay for TestGuard', self.run_gate('--drift-only').stdout)
        (self.root / 'guard.go').write_text('gone')
        self.assertIn('mutation site changed', self.run_gate('--drift-only').stdout)
        self.assertFalse((self.root / 'spawned').exists())

    def test_drift_only_rejects_edit_during_validation(self):
        runner = self.root / 'scripts/tla_gate.py'
        runner.write_text(runner.read_text().replace('    inventory = "verification/code-mutations.json"',
            '    (DIR / "Tiny.tla").write_text("changed")\n    inventory = "verification/code-mutations.json"'))
        result = self.run_gate('--drift-only')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('verification invalidated:', result.stdout)
        self.assertIn('verification/tla/Tiny.tla', result.stdout)

    def test_drift_only_rejects_untracked_writer_after_scan(self):
        (self.root / 'new.sql').write_text('SELECT 1')
        runner = self.root / 'scripts/tla_gate.py'
        runner.write_text(runner.read_text().replace('    manifest = json.loads',
            '    (ROOT / "new.sql").write_text("DELETE FROM events")\n    manifest = json.loads'))
        result = self.run_gate('--drift-only')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('verification invalidated:', result.stdout)
        self.assertIn('new.sql', result.stdout)

    def test_normal_and_partial(self):
        result = self.run_gate()
        self.assertEqual(result.returncode, 0, result.stdout)
        result = self.run_gate('Tiny.cfg')
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn('PARTIAL', result.stdout)
        receipt = json.loads(next((self.root / '_scratch/tla').glob('*/receipt.json')).read_text())
        self.assertIn('scripts/tla_gate.py', receipt['inputs'])
        self.assertEqual(receipt['runtime']['workers'], 2)

    def test_faults(self):
        for fault in ('exit99', 'extra-error', 'missing-counts', 'unfinished', 'timeout', 'zero-states', 'queued',
                      'must-fail-passes', 'wrong-reason', 'oom-kill', 'jvm-crash', 'truncated', 'garbled', 'interleaved', 'missing-output'):
            for jobs in (1, 4):
                with self.subTest(fault=fault, jobs=jobs):
                    result = self.run_gate(fault=fault, jobs=jobs)
                    self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertTrue(list((self.root / '_scratch/tla').rglob('*.log')))
        self.assertFalse(list((self.root / '_scratch/tla').glob('*/task-*')))

    def test_serial_and_concurrent_classifications_match(self):
        receipts = []
        for jobs in (1, 4):
            before = set((self.root / '_scratch/tla').glob('*/receipt.json')) if (self.root / '_scratch/tla').exists() else set()
            result = self.run_gate(jobs=jobs)
            self.assertEqual(result.returncode, 0, result.stdout)
            path, = set((self.root / '_scratch/tla').glob('*/receipt.json')) - before
            receipt = json.loads(path.read_text())
            self.assertTrue(receipt['complete'])
            receipts.append([(c['config'], c['exit'], c['ok']) for c in receipt['checks']])
        self.assertEqual(receipts[0], receipts[1])

    def test_simultaneous_runs_own_distinct_state_and_temp_directories(self):
        commands = [['bash', str(self.root / 'scripts/tla.sh')]] * 2
        processes = [subprocess.Popen(command, env=self.env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT) for command in commands]
        outputs = [process.communicate(timeout=20)[0] for process in processes]
        for process, output in zip(processes, outputs):
            self.assertEqual(process.returncode, 0, output)
        paths = [json.loads(line) for line in (self.root / '_scratch/paths.jsonl').read_text().splitlines()]
        self.assertEqual(len(paths), 6)
        for column in (0, 1):
            self.assertEqual(len({row[column] for row in paths}), 6)

    def test_resource_limits(self):
        for jobs in (0, 5):
            self.assertNotEqual(self.run_gate(jobs=jobs).returncode, 0)
        self.env['TLA_HEAP_MB'] = '4096'
        self.assertNotEqual(self.run_gate().returncode, 0)

    def test_config_changes(self):
        path = self.configs / 'Tiny.cfg'
        original = path.read_text()
        for text in ('', 'SPECIFICATION Spec\n', original + 'PROPERTY Other\n', original.replace('Safe', 'Other')):
            path.write_text(text)
            self.commit()
            self.assertNotEqual(self.run_gate().returncode, 0)
        path.unlink()
        self.commit()
        result = self.run_gate()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('Tiny.cfg', result.stdout)

    def test_spec_changes_need_manifest_review(self):
        (self.configs / 'Tiny.tla').write_text('Safe == TRUE\n')
        self.commit()
        result = self.run_gate()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('Tiny.tla', result.stdout)

    def test_isolated_multiline_property(self):
        path = self.configs / 'mutations/Tiny.live.cfg'
        path.write_text(path.read_text() + ' Other\n')
        self.assertNotEqual(self.run_gate('--refresh-manifest').returncode, 0)
        self.assertNotEqual(self.run_gate().returncode, 0)

    def test_dirty_full_gate_rejected(self):
        (self.root / 'uncommitted.txt').write_text('working change')
        result = self.run_gate()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('clean committed tree', result.stdout)
        self.assertFalse((self.root / '_scratch/tla').exists())
        result = self.run_gate('Tiny.cfg')
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn('PARTIAL', result.stdout)

    def test_changed_input_or_head_invalidates_run(self):
        for fault in ('change-head', 'change-input'):
            with self.subTest(fault=fault):
                result = self.run_gate('Tiny.cfg', fault=fault)
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn('verification invalidated: changed', result.stdout)

    def test_changed_content_with_same_dirty_status_invalidates(self):
        (self.configs / 'Tiny.tla').write_text('developer version')
        self.assertEqual(self.run_gate('--refresh-manifest').returncode, 0)
        self.git('add', 'verification/tla/checks.json')
        self.git('commit', '-qm', 'manifest')
        result = self.run_gate('Tiny.cfg', fault='change-input')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('verification invalidated: changed verification/tla/Tiny.tla', result.stdout)

    def test_wrong_jar(self):
        self.env['TLA2TOOLS'] = str(self.root / 'java')
        self.assertNotEqual(self.run_gate().returncode, 0)

    def test_status_gate_mutant_is_detected(self):
        runner = self.root / 'scripts/tla_gate.py'
        runner.write_text(runner.read_text().replace('code == 0', 'True').replace('code == 12', 'True').replace('code == 13', 'True'))
        self.commit()
        self.assertEqual(self.run_gate(fault='exit99').returncode, 0, 'fault oracle no longer distinguishes a bypassed status gate')

    def test_sigterm_reaps_owned_child(self):
        process = subprocess.Popen(['bash', str(self.root / 'scripts/tla.sh'), 'Tiny.cfg'], env=dict(self.env, FAULT='timeout', TLA_TIMEOUT_SECONDS='30'), stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            marker = self.configs / '_scratch/child-pid'
            deadline = time.monotonic() + 5
            while not marker.exists() and time.monotonic() < deadline:
                time.sleep(0.01)
            self.assertTrue(marker.exists())
            child = int(marker.read_text())
            process.send_signal(signal.SIGTERM)
            self.assertEqual(process.wait(timeout=10), 143)
            receipt, = (self.root / '_scratch/tla').glob('*/receipt.json')
            self.assertFalse(json.loads(receipt.read_text())['complete'])
            with self.assertRaises(ProcessLookupError):
                os.kill(child, 0)
        finally:
            if process.poll() is None:
                process.kill()
                process.wait()


if __name__ == '__main__':
    unittest.main()
