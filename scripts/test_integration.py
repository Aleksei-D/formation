"""No network or GitHub credentials required. Exercise positive and negative gates."""
import copy
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import check_delivery as policy
import integration as delivery


class Integration(unittest.TestCase):
    def setUp(self):
        self.base, self.head = "b" * 40, "a" * 40
        branch = "codex/fd-07-integration"
        repo = {"full_name": delivery.REPO, "id": 1}
        self.record = {"id": "FD-07", "pr": 12, "branch": branch, "head": self.head,
                       "base": self.base, "tree": "c" * 40, "entry": "- **FD-07** pilot"}
        self.pr = {"number": 12, "state": "open", "draft": False, "html_url": "url",
                   "mergeable": True, "mergeable_state": "clean",
                   "head": {"ref": branch, "repo": repo, "sha": self.head},
                   "base": {"ref": "dev", "repo": repo, "sha": self.base}}
        self.run_data = {"id": 24, "status": "completed", "conclusion": "success", "run_attempt": 1,
                         "html_url": "run", "path": delivery.WORKFLOW, "event": "pull_request",
                         "head_sha": self.head, "head_branch": branch, "head_repository": repo,
                         "pull_requests": [copy.deepcopy(self.pr)]}
        self.jobs = [{"run_id": 24, "head_sha": self.head, "name": n, "status": "completed",
                      "conclusion": "success"} for n in policy.JOBS]
        self.record["ci"] = {"run": 24, "attempt": 1, "ci_url": "run"}

    def test_green_squash_binds_sha(self):
        with patch.object(delivery, "api", side_effect=[
                self.pr, {"workflow_runs": [self.run_data]}, {"jobs": self.jobs},
                self.pr, {"merged": True, "sha": "squashed"}]) as api:
            self.assertEqual(delivery.merge(self.record, 12, self.head), "squashed")
            api.assert_called_with("pulls/12/merge", "PUT", {"merge_method": "squash", "sha": self.head})

    def test_no_merge_on_wrong_pr_sha_or_new_attempt(self):
        with patch.object(delivery, "api") as api:
            for number, head in [(13, self.head), (12, self.base)]:
                with self.assertRaises(ValueError):
                    delivery.merge(self.record, number, head)
            api.assert_not_called()
            with patch.object(delivery, "ci", return_value={**self.record["ci"], "attempt": 2}):
                with self.assertRaises(ValueError):
                    delivery.merge(self.record, 12, self.head)
            api.assert_not_called()

    def test_red_pending_stale_and_unrelated_runs(self):
        for changes in ({"conclusion": "failure"}, {"status": "in_progress"}, {"event": "push"},
                        {"head_sha": self.base}, {"pull_requests": []}, {"path": "other.yml"},
                        {"pull_requests": [{**self.pr, "number": 99}]}):
            with self.subTest(changes=changes), self.assertRaises(ValueError):
                delivery.check_run(self.record, [{**self.run_data, **changes}], lambda _: self.jobs)
        with self.assertRaises(ValueError):
            delivery.check_run(self.record, [self.run_data, {**self.run_data, "id": 25,
                               "conclusion": "failure"}], lambda _: self.jobs)

    def test_all_jobs_same_run_required(self):
        for changes in ({"conclusion": "skipped"}, {"head_sha": self.base}, {"run_id": 5}):
            jobs = [self.jobs[0], {**self.jobs[1], **changes}]
            with self.assertRaises(ValueError):
                delivery.check_run(self.record, [self.run_data], lambda _: jobs)
        with self.assertRaises(ValueError):
            delivery.check_run(self.record, [self.run_data], lambda _: self.jobs[:1])

    def test_changed_base_or_head_before_merge(self):
        for side in ("head", "base"):
            latest = copy.deepcopy(self.pr)
            latest[side]["sha"] = "f" * 40
            with patch.object(delivery, "api", side_effect=[
                    self.pr, {"workflow_runs": [self.run_data]}, {"jobs": self.jobs}, latest]) as api:
                with self.assertRaises(ValueError):
                    delivery.merge(self.record, 12, self.head)
                self.assertTrue(all(len(c.args) == 1 for c in api.call_args_list))

    def test_pr_resume_no_duplicate_and_no_fork(self):
        with patch.object(delivery, "api", side_effect=[
                {"object": {"sha": self.base}}, {"object": {"sha": self.head}}, [self.pr]]) as api:
            self.assertEqual(delivery.publish(self.record)["pr"], 12)
            self.assertEqual(api.call_count, 3)
        self.pr["head"]["repo"] = {"full_name": "fork/formation"}
        with self.assertRaises(ValueError):
            delivery.open_pr(self.pr, self.record)

    def test_sync_checks_actual_tree_and_dev(self):
        self.pr.update(merged=True, merge_commit_sha="squashed")
        commit = {"parents": [{"sha": self.base}], "commit": {"tree": {"sha": self.record["tree"]}}}
        with patch.object(delivery, "api", side_effect=[self.pr, commit, {"object": {"sha": "tip"}},
                                                        {"status": "ahead"}]):
            with patch.object(delivery, "check_diff", return_value=self.record["entry"]):
                self.assertEqual(delivery.sync(self.record)["synced_dev"], "tip")
        commit["commit"]["tree"]["sha"] = "changed"
        with patch.object(delivery, "api", side_effect=[self.pr, commit]), self.assertRaises(ValueError):
            delivery.sync(self.record)

    def test_fm_requires_accepted_snapshot(self):
        with tempfile.TemporaryDirectory() as folder:
            with (patch.object(delivery.fd, "context", return_value={"base": self.head,
                        "branch": "codex/fm-001-start"}),
                  patch.object(delivery.fd, "git", return_value=""),
                  patch.object(delivery, "check_diff", return_value="entry"),
                  patch.object(delivery.fd, "load", return_value={"id": "FM-001"})):
                with self.assertRaises(ValueError):
                    delivery.verify_local("FM-001", Path(folder))

    def test_delivery_record_and_ruleset(self):
        self.assertEqual(policy.branch_task(self.record["branch"]), "FD-07")
        with self.assertRaises(ValueError):
            policy.entry("- **FM-001** unrelated", "FD-07")
        with self.assertRaises(ValueError):
            policy.branch_task("main")
        rules = json.loads((delivery.fd.ROOT / ".github/dev-ruleset.json").read_text())
        self.assertEqual(rules["conditions"]["ref_name"]["include"], ["refs/heads/dev"])
        self.assertEqual(rules["bypass_actors"], [])
        config = {r["type"]: r.get("parameters") for r in rules["rules"]}
        self.assertEqual(config["pull_request"]["allowed_merge_methods"], ["squash"])
        self.assertTrue(config["required_status_checks"]["strict_required_status_checks_policy"])
