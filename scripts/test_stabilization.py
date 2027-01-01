"""FD-07.1. Real temporary Git, local CLI and simulated GitHub responses only."""
from pathlib import Path
import tempfile
from types import SimpleNamespace
from unittest.mock import patch

import check_delivery as policy
import feature_delivery as fd
import integration
from test_feature_delivery import Fixture, TASK


class Stabilization(Fixture):
    def setUp(self):
        super().setUp()
        self.branch = "codex/fm-001-audit"
        self.tracker = self.repo / "docs/BACKLOG.md"
        self.git("branch", "dev")
        self.git("update-ref", "refs/remotes/origin/dev", "HEAD")
        self.git("switch", "-c", self.branch)
        self.enterContext(patch.multiple(fd, ROOT=self.repo, DOCS=self.repo / "docs",
                                         PLAN=self.plan, BACKLOG=self.tracker))
        self.api = self.enterContext(patch.object(integration, "api", side_effect=AssertionError("No network")))

    def ref(self, name="HEAD"):
        return self.git("rev-parse", name).decode().strip()

    def commit(self, message):
        self.git("add", ".")
        self.git("commit", "-qm", message)
        return self.ref()

    def entry(self, task):
        text = self.tracker.read_text(encoding="utf-8")
        self.tracker.write_text(text.replace("## Открытые гипотезы",
                                             f"- **{task}** Fixture\n\n## Открытые гипотезы"), encoding="utf-8")

    def promote(self):
        self.git("update-ref", "refs/heads/dev", "HEAD")
        self.git("update-ref", "refs/remotes/origin/dev", "HEAD")

    def admit(self):
        self.gate()
        self.entry("DOC-001")
        self.commit("fixture gate")
        policy.check_diff(self.ref("origin/dev"), self.ref(), "DOC-001")
        self.promote()

    def candidate_on_dev(self):
        self.admit()
        self.approved()
        self.entry(TASK)
        path = self.repo / "docs/delivery/FM-001.md"
        path.parent.mkdir()
        path.write_text("FM-001 test fixture")
        self.git("add", ".")

    def accept(self):
        self.sha = self.call("CANDIDATE")["candidate"]
        self.call("TEST", data=self.receipts("checks"))
        for role in fd.ROLES:
            self.review(role)
        self.call("VERIFY", data=self.receipts("criteria"))
        return self.call("ACCEPT", data=dict(candidate=self.sha, evidence="fixture"))["trailer"]

    def execute(self, action, **kwargs):
        return integration.execute(SimpleNamespace(task=TASK, action=action, **kwargs), self.record.parent)

    def test_service_types_and_documentation_only(self):
        self.assertEqual(policy.branch_task("codex/fd-07.1-tools"), "FD-07.1")
        self.assertEqual(policy.branch_task("codex/doc-002-gate"), "DOC-002")
        self.entry("FD-07.1")
        self.commit("tools")
        policy.check_diff(self.ref("dev"), self.ref(), "FD-07.1")
        (self.repo / "unexpected.bin").write_bytes(b"fixture")
        self.commit("out of scope")
        with self.assertRaisesRegex(ValueError, "только инструменты"):
            policy.check_diff(self.ref("dev"), self.ref(), "FD-07.1")
        self.promote()
        self.entry("DOC-002")
        (self.repo / "unexpected.bin").write_bytes(b"other")
        self.commit("out of scope")
        with self.assertRaisesRegex(ValueError, "только документацию"):
            policy.check_diff(self.ref("dev"), self.ref(), "DOC-002")

    def test_checkbox_and_journal_do_not_authorize(self):
        self.plan.write_text(self.plan.read_text().replace("[ ] **1.1**", "[x] **1.1**"))
        self.entry(TASK)
        self.commit("invalid gate")
        self.call("NEXT", None, error="1.1")
        with self.assertRaises(ValueError):
            policy.check_diff(self.ref("dev"), self.ref(), TASK)
        self.gate()
        for old, new in (("local-model-only", "app"), (self.version, "bad")):
            text = self.registry.read_text()
            self.registry.write_text(text.replace(old, new))
            with self.assertRaises(ValueError):
                fd.model_gate()
            self.registry.write_text(text)

    def test_missing_or_stale_receipt_and_unmerged_dependency(self):
        self.candidate_on_dev()
        trailer = self.accept()
        self.assertEqual(self.call("NEXT", None)["id"], TASK)
        self.call("START", "FM-002", revision=0, error="SYNC")
        self.commit("no trailer")
        with self.assertRaisesRegex(ValueError, "квитанции"):
            policy.check_diff(self.ref("dev"), self.ref(), TASK)
        (self.repo / "docs/delivery/FM-001.md").write_text("FM-001 modified")
        self.commit("stale\n\n" + trailer)
        with self.assertRaisesRegex(ValueError, "дереву"):
            policy.check_diff(self.ref("dev"), self.ref(), TASK)
        self.git("switch", "-c", "codex/fm-002-next", "dev")
        self.call("START", "FM-002", revision=0, error="SYNC")

    def test_replan_before_opening_pr(self):
        self.candidate_on_dev()
        trailer = self.accept()
        self.commit("approved\n\n" + trailer)
        self.execute("FINALIZE")
        self.git("switch", "dev")
        self.git("commit", "--allow-empty", "-qm", "advance")
        self.promote()
        self.git("switch", self.branch)
        self.assertEqual(self.call("NEXT", None)["next"], "REPLAN")
        self.git("merge", "--no-edit", "dev")
        data = dict(base=self.ref("dev"), head=self.ref(), evidence="new base")
        s = self.call("REPLAN", data=data)
        self.assertNotIn("acceptance", s)
        self.assertIn(trailer, str(fd.load(self.record)["history"]))
        self.call("APPROVE", data=dict(decision="DOC-001", spec=s["spec"], evidence="fresh"))
        trailer = self.accept()
        self.git("commit", "--allow-empty", "-qm", "approved again\n\n" + trailer)
        self.assertEqual(self.execute("FINALIZE")["base"], self.ref("dev"))

    def test_replan_guards_open_pr_and_merged_record(self):
        self.candidate_on_dev()
        trailer = self.accept()
        head = self.commit("approved\n\n" + trailer)
        rec = self.execute("FINALIZE")
        rec["pr"] = 11
        state = fd.load(self.record)
        data = dict(head=head, base=self.ref("dev"), evidence="fixture")
        ctx = fd.context()
        with self.assertRaisesRegex(ValueError, "интегрирована"):
            integration.replan(state, dict(rec, merged=head), ctx, data["base"], data)
        self.api.side_effect = None
        self.api.return_value = self.pr(rec)
        with self.assertRaisesRegex(ValueError, "REOPEN"):
            integration.replan(state, rec, ctx, data["base"], data)
        self.git("switch", "dev")
        self.git("commit", "--allow-empty", "-qm", "advance")
        self.promote()
        self.git("switch", self.branch)
        self.git("merge", "--no-edit", "dev")
        ctx = fd.context()
        data.update(head=self.ref(), base=self.ref("origin/dev"))
        self.api.return_value["base"]["sha"] = data["base"]
        integration.replan(state, rec, ctx, data["base"], data)
        self.api.return_value["state"] = "closed"
        with self.assertRaisesRegex(ValueError, "открытый PR"):
            integration.replan(state, rec, ctx, data["base"], data)

    def test_scan_broken_integration(self):
        folder = self.record.parent / "integration"
        folder.mkdir(parents=True)
        (folder / "FM-001.json").write_text("{}")
        self.assertIn("integration/FM-001.json", self.call("RECOVER", "SCAN")["errors"][0])
        self.call("NEXT", None, error="integration/")

    def pr(self, rec):
        repo = {"id": 1, "full_name": integration.REPO}
        return dict(number=11, state="open", draft=False, html_url="fixture",
                    mergeable=True, mergeable_state="clean",
                    head=dict(sha=rec["head"], ref=self.branch, repo=repo),
                    base=dict(sha=rec["base"], ref="dev", repo=repo))

    def test_from_next_through_squash_and_sync_to_fresh_clone(self):
        self.assertEqual(self.call("NEXT", None)["id"], TASK)
        self.candidate_on_dev()
        trailer = self.accept()
        head = self.commit("fixture\n\n" + trailer)
        rec = self.execute("FINALIZE")
        pr = self.pr(rec)
        policy.check_pr(pr)
        run = dict(id=101, run_attempt=1, event="pull_request", head_branch=self.branch, head_sha=head,
                   head_repository=pr["head"]["repo"], pull_requests=[pr], path=integration.WORKFLOW,
                   status="completed", conclusion="success", html_url="ci")
        jobs = [dict(name=name, head_sha=head, run_id=101, status="completed", conclusion="success")
                for name in policy.JOBS]
        green = [pr, {"workflow_runs": [run]}, {"jobs": jobs}, pr]
        self.api.side_effect = [{"object": {"sha": rec["base"]}}, {"object": {"sha": head}}, [], pr]
        self.execute("PR", head=head)
        self.api.side_effect = green
        self.execute("CI")
        self.api.side_effect = [pr, {"workflow_runs": [dict(run, conclusion="failure")]}]
        with self.assertRaises(ValueError):
            self.execute("CI")
        self.assertNotIn("ci", self.call("STATUS")["integration"])
        self.api.side_effect = green
        self.execute("CI")

        def squash(endpoint, method, body):
            self.assertEqual((endpoint, method), ("pulls/11/merge", "PUT"))
            self.assertEqual(body["sha"], head)
            self.git("switch", "dev")
            self.git("merge", "--squash", self.branch)
            return dict(merged=True, sha=self.commit("fixture\n\n" + body["commit_message"]))

        responses = iter(green)
        self.api.side_effect = lambda *args: next(responses) if len(args) == 1 else squash(*args)
        merged = self.execute("MERGE", pr=11, head=head)["merged"]
        self.assertEqual(self.call("NEXT", None)["next"], "SYNC")
        self.promote()
        self.assertEqual(self.call("NEXT", None)["next"], "SYNC")
        commit = dict(parents=[dict(sha=rec["base"])], commit=dict(
            tree=dict(sha=self.ref("HEAD^{tree}")), message=fd.git("log", "-1", "--format=%B")))
        missing = dict(commit, commit=dict(commit["commit"], message="lost"))
        self.api.side_effect = [dict(pr, merged=True, merge_commit_sha=merged), missing]
        with self.assertRaisesRegex(ValueError, "Утеряна"):
            self.execute("SYNC")
        self.api.side_effect = [dict(pr, merged=True, merge_commit_sha=merged), commit,
                                {"object": {"sha": merged}}]
        self.assertEqual(self.execute("SYNC")["synced_dev"], merged)
        self.promote()
        self.call("REPLAN", data={}, error="уже в dev")
        self.assertEqual(self.call("NEXT", None)["id"], "FM-002")

        dest = tempfile.TemporaryDirectory()
        self.addCleanup(dest.cleanup)
        clone = Path(dest.name) / "fresh"
        self.git("clone", "--no-local", "-b", "dev", str(self.repo), str(clone))
        self.repo, self.tool = clone, clone / "scripts/feature_delivery.py"
        self.assertEqual(self.call("STATUS")["merged"], merged)
        self.assertEqual(self.call("NEXT", None)["next"], "START FM-002")
        self.git("switch", "--detach", rec["base"])
        self.call("NEXT", None, error="Обновите ветку")
        self.git("switch", "dev")
        self.assertFalse((clone / ".pipeline").exists())
        source = clone / "docs/gdd/mvp_specification.md"
        source.write_bytes(source.read_bytes() + b"\n")
        self.assertEqual(self.call("NEXT", None)["id"], "FM-002")
        source.write_bytes(source.read_bytes() + b"fixture change\n")
        missing = self.call("NEXT", None, error="перепроверка")
        prefix = missing["error"].split(" — ")[1].split("<")[0]
        self.tracker = clone / "docs/BACKLOG.md"
        self.entry("DOC-002")
        with self.tracker.open("a", encoding="utf-8") as stream:
            stream.write("\n" + prefix + "DOC-002\n")
        (clone / "docs/delivery/DOC-002.md").write_text("FM-001 repeated")
        self.commit("repeat verification")
        self.promote()
        self.assertEqual(self.call("NEXT", None)["next"], "START FM-002")

    def test_duplicate_entry_and_incomplete_task_step(self):
        self.entry("FD-07.1")
        self.entry("FD-07.1")
        self.commit("duplicate")
        with self.assertRaisesRegex(ValueError, "одна запись"):
            policy.check_diff(self.ref("dev"), self.ref(), "FD-07.1")
        self.git("restore", "--source=dev", "docs/BACKLOG.md")
        self.entry("DOC-001")
        self.gate()
        self.plan.write_text(self.plan.read_text().replace("[ ] **1.2**", "[x] **1.2**"))
        self.commit("premature closure")
        with self.assertRaisesRegex(ValueError, "все поставки"):
            policy.check_diff(self.ref("dev"), self.ref(), "DOC-001")

    def test_missing_protocol_fails_before_tests(self):
        self.admit()
        self.approved()
        self.entry(TASK)
        self.git("add", ".")
        self.call("CANDIDATE", error="docs/delivery/FM-001.md")

    def test_incomplete_clone_cannot_fall_back_to_local_acceptance(self):
        self.git("remote", "add", "origin", str(self.repo))
        self.git("update-ref", "-d", "refs/remotes/origin/dev")
        self.call("NEXT", None, error="fetch origin dev")

    def test_rejects_fork_and_non_dev_promotion(self):
        pr = self.pr(dict(head=self.ref(), base=self.ref()))
        pr["head"]["repo"] = dict(id=2)
        with self.assertRaises(ValueError):
            policy.check_pr(pr)
        pr["base"]["ref"] = "main"
        pr["head"]["repo"] = pr["base"]["repo"]
        with self.assertRaisesRegex(ValueError, "только из dev"):
            policy.check_pr(pr)
