"""Exercise the real CLI in a disposable repository, with no game code."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
TASK = "FM-001"


class Fixture(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.repo = Path(temp.name)
        self.tool = self.repo / "scripts/feature_delivery.py"
        self.tool.parent.mkdir()
        for file in ("feature_delivery.py", "integration.py", "receipts.py", "check_delivery.py"):
            shutil.copy(ROOT / "scripts" / file, self.tool.parent / file)
        shutil.copy(ROOT / ".gitignore", self.repo)
        for rel in ("BACKLOG.md", "mvp_development_plan.md", "balance/mvp_cases.md",
                    "balance/mvp_balance.md", "gdd/mvp_technical_design.md",
                    "gdd/mvp_specification.md", "gdd/10_system_requirements.md"):
            path = self.repo / "docs" / rel
            path.parent.mkdir(exist_ok=True, parents=True)
            shutil.copy(ROOT / "docs" / rel, path)
        # Keep real cards, but never reuse project deliveries or gate decisions in a fixture.
        tracker = self.repo / "docs/BACKLOG.md"
        prefix = tracker.read_text(encoding="utf-8").split("## Журнал поставок")[0]
        tracker.write_text(prefix + "## Журнал поставок\n\n## Открытые гипотезы\n", encoding="utf-8")
        self.plan = self.repo / "docs/mvp_development_plan.md"
        self.version = (self.repo / "docs/gdd/mvp_specification.md").read_text(encoding="utf-8").split('version: "')[1].split('"')[0]
        self.registry = self.repo / "docs/gdd/decisions.md"
        self.registry.write_text(f'---\nversion: "{self.version}"\n---\n', encoding="utf-8")
        self.plan.write_text(f'---\ngdd: "{self.version}"\n---\n- [ ] **1.1**\n- [ ] **1.2**\n- [ ] **1.3**\n', encoding="utf-8")
        self.git("init", "-b", "main")
        self.git("add", ".")
        self.git("commit", "-qm", "fixture")
        self.record = self.repo / ".pipeline/FM-001.json"
        self.revision = 0

    def git(self, *args):
        return subprocess.check_output(["git", "-c", "user.email=test@example.invalid",
                                        "-c", "user.name=Fixture", "-c", "commit.gpgsign=false",
                                        *args], cwd=self.repo, stderr=subprocess.PIPE)

    def call(self, action, task=TASK, data=None, error=None, revision=None):
        cmd = [sys.executable, "-B", str(self.tool), action]
        if task:
            cmd.append(task)
        if data is not None:
            cmd.extend(["--input", "-"])
        if action not in ("STATUS", "NEXT", "RESUME", "RECOVER"):
            cmd.extend(["--revision", str(self.revision if revision is None else revision)])
        p = subprocess.run(cmd, input=json.dumps(data), capture_output=True, encoding="utf-8",
                           cwd=self.repo, env={**os.environ, "PYTHONUTF8": "1"})
        self.assertEqual(p.returncode, int(error is not None), p.stdout + p.stderr)
        out = json.loads(p.stdout)
        if error is not None:
            self.assertIn(error, out["error"])
        elif task == TASK and "revision" in out:
            self.revision = out["revision"]
        return out

    def gate(self):
        self.registry.write_text(f'---\nversion: "{self.version}"\n'
                                 f'model_1_1: "DOC-001 2027-01-01 local-model-only {self.version}"\n---\n')
        self.plan.write_text(self.plan.read_text().replace("[ ] **1.1**", "[x] **1.1**"))

    def approved(self):
        pkg = self.call("START")
        self.gate()
        approval = dict(spec=pkg["spec"], decision="DOC-001", evidence="fixture owner")
        self.call("APPROVE", data=approval)
        self.pkg = pkg["package"]

    def candidate(self):
        (self.repo / "fixture.txt").write_text(str(self.revision))
        self.sha = self.call("CANDIDATE")["candidate"]

    def receipts(self, group, status="PASS"):
        return dict(candidate=self.sha, results={
            key: dict(status=status, evidence="fixture results") for key in self.pkg[group]})

    def review(self, role, status="PASS", **kwargs):
        return self.call("REVIEW", data=dict(candidate=self.sha, role=role, status=status,
                                             evidence="fixture review", **kwargs))


class Delivery(Fixture):
    def test_read_only_recovery_and_unsatisfied_decision(self):
        self.assertIn("1.1", self.call("NEXT", None)["next"])
        self.call("START", "FM-999", error="Неизвестный ID")
        self.call("START", "FM-002", error="FM-001")
        self.assertFalse(self.record.exists())
        pkg = self.call("START")
        original = self.record.read_bytes()
        self.assertEqual(self.call("RESUME"), pkg)
        self.assertEqual(self.call("RECOVER", "SCAN")["tasks"], [pkg])
        self.assertEqual(self.call("STATUS"), pkg)
        self.assertEqual(len(pkg["open_criteria"]), 5)
        self.call("APPROVE", data=dict(spec=pkg["spec"], decision="fixture", evidence="fixture"),
                  error="1.1")
        self.call("START", revision=0, error="revision")
        self.assertEqual(original, self.record.read_bytes())
        self.assertFalse(self.git("status", "--porcelain"))

    def test_local_acceptance_and_next_dependency(self):
        self.approved()
        self.call("CANDIDATE", error="не изменился")
        self.candidate()
        self.call("TEST", data=self.receipts("checks"))
        self.review("reviewer")
        self.call("VERIFY", data=self.receipts("criteria"), error="ревью")
        self.review("guardian")
        self.call("VERIFY", data=self.receipts("criteria"))
        accept = dict(candidate=self.sha, evidence="fixture report")
        self.call("BLOCK", data={"evidence": "fixture block"})
        self.call("ACCEPT", data=accept, error="BLOCK")
        self.call("UNBLOCK", data={"evidence": "fixture resolved"})
        self.assertEqual(self.call("ACCEPT", data=accept)["phase"], "ACCEPTED")
        self.assertEqual(self.call("NEXT", None)["id"], "FM-002")

    def test_missing_failed_and_stale_results(self):
        self.approved()
        self.candidate()
        review = dict(candidate=self.sha, role="reviewer", status="PASS", evidence="fixture")
        for status in ("FAIL", "UNAVAILABLE", "NOT_RUN"):
            self.call("TEST", data=self.receipts("checks", status))
            self.call("REVIEW", data=review, error="TEST")
        self.call("TEST", data=self.receipts("checks"))
        self.review("guardian")
        self.review("reviewer")
        incomplete = self.receipts("criteria")
        incomplete["results"].pop("AC-05")
        self.call("VERIFY", data=incomplete, error="AC-05")
        self.call("VERIFY", data=self.receipts("criteria"))
        old = dict(candidate=self.sha, evidence="fixture")
        (self.repo / "new-file").write_text("changed")
        self.call("ACCEPT", data=old, error="CANDIDATE")
        self.assertEqual(len(self.call("RESUME")["open_criteria"]), 5)
        self.candidate()
        self.call("ACCEPT", data=old, error="CANDIDATE")
        self.assertEqual(self.call("RESUME")["phase"], "TEST")
        self.assertIn(old["candidate"], self.record.read_text(encoding="utf-8"))

    def test_replan_and_change_of_base(self):
        self.approved()
        old = self.call("STATUS")["spec"]
        p = self.repo / "docs/balance/mvp_balance.md"
        p.write_text(p.read_text(encoding="utf-8") + "\nupdated", encoding="utf-8")
        self.call("CANDIDATE", error="требования")
        self.assertFalse(self.call("RESUME")["approval_valid"])
        self.assertNotIn("approval", self.call("START"))
        self.call("APPROVE", data=dict(spec=old, decision="fixture", evidence="old"), error="редакции")
        self.git("commit", "--allow-empty", "-qm", "new base")
        self.assertIn("base", self.call("RESUME")["next"])

    def test_remediation_persists_and_requires_re_review(self):
        self.approved()
        self.candidate()
        self.call("TEST", data=self.receipts("checks"))
        self.review("reviewer", "FAIL", findings={"R-001": "fixture"})
        for n in (1, 2):
            fix = dict(candidate=self.sha, evidence="fixture reproduction")
            self.call("FIX", data=fix)
            self.assertEqual(self.call("RESUME")["rounds"], n)
            before = self.record.read_bytes()
            self.call("FIX", data=fix, error="CANDIDATE")
            self.assertEqual(before, self.record.read_bytes())
            self.candidate()
            self.call("TEST", data=self.receipts("checks"))
            if n == 1:
                self.review("reviewer", "FAIL", findings={"R-001": "still open"})
        self.review("guardian")
        self.assertEqual(self.call("RESUME")["phase"], "REVIEW")
        self.assertEqual(self.review("reviewer", resolved=["R-001"])["phase"], "VERIFY")

    def test_repair_can_retry_after_non_green_test(self):
        self.approved()
        self.candidate()
        self.call("TEST", data=self.receipts("checks"))
        self.review("reviewer", "FAIL", findings={"R-001": "fixture"})
        self.call("FIX", data=dict(candidate=self.sha, evidence="fixture"))
        self.candidate()
        for outcome in ("FAIL", "NOT_RUN", "UNAVAILABLE"):
            self.call("TEST", data=self.receipts("checks", outcome))
            self.assertEqual(self.call("RESUME")["rounds"], 1)
            self.candidate()
        self.call("TEST", data=self.receipts("checks"))
        self.review("reviewer", resolved=["R-001"])
        self.assertEqual(self.review("guardian")["phase"], "VERIFY")

    def test_scan_isolates_corrupt_record_and_lock(self):
        self.call("START")
        lock = self.record.with_name("write.lock")
        lock.touch()
        self.call("BLOCK", data={"evidence": "fixture"}, error="write.lock")
        self.assertTrue(self.call("RECOVER", "SCAN")["locked"])
        lock.unlink()
        self.record.write_text("{}")
        self.assertTrue(self.call("RECOVER", "SCAN")["errors"])
        self.call("NEXT", None, error="запись")
        self.assertEqual(self.record.read_text(), "{}")

    def test_three_failed_rounds_block_further_changes(self):
        self.approved()
        self.candidate()
        for n in range(4):
            self.call("TEST", data=self.receipts("checks"))
            state = self.review("reviewer", "FAIL", findings={"R-001": "unresolved"})
            fix = dict(candidate=self.sha, evidence="fixture")
            if n == 3:
                self.assertEqual(state["phase"], "BLOCKED")
                self.call("FIX", data=fix, error="лимит")
            else:
                self.call("FIX", data=fix)
                self.candidate()

    def test_worktrees_share_state_but_cannot_mix_candidates(self):
        self.approved()
        primary = self.repo
        with tempfile.TemporaryDirectory() as parent:
            path = Path(parent) / "linked"
            self.git("worktree", "add", "-b", "other", str(path))
            self.repo = path
            self.tool = path / "scripts/feature_delivery.py"
            state = self.call("RESUME")
            self.assertEqual(state["path"], str(primary.resolve()))
            self.assertIn("worktree", " ".join(state["issues"]))
            self.call("CANDIDATE", error="branch")


if __name__ == "__main__":
    unittest.main()
