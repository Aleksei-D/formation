"""FD-07. An explicit command per external write. No credentials in checkpoints."""
import json
import re
import subprocess
from datetime import datetime, timezone
from urllib.parse import urlencode

import feature_delivery as fd
from check_delivery import JOBS, TASK, branch_task, check_diff
import receipts

REPO = "Aleksei-D/formation"
TARGET = "dev"
WORKFLOW = ".github/workflows/ci.yml"


def api(path, method="GET", body=None):
    cmd = ["gh", "api", "--hostname", "github.com", "--method", method, f"repos/{REPO}/{path}"]
    if body is not None:
        cmd.extend(["--input", "-"])
    result = subprocess.run(cmd, input=json.dumps(body), text=True, encoding="utf-8",
                            capture_output=True, cwd=fd.ROOT, timeout=45)
    fd.require(result.returncode == 0, result.stderr.strip() or "Ошибка GitHub API")
    return json.loads(result.stdout)


def remote(ref):
    return api(f"git/ref/heads/{ref}")["object"]["sha"]


def replan(state, record, ctx, dev, data):
    """Allow a new approval on a descendant of dev, even before publishing a PR."""
    fd.field(data, "evidence")
    fd.require(ctx["branch"] == state["branch"] and ctx["worktree"] == state["worktree"]
               and data.get("head") == ctx["base"] and data.get("base") == dev
               and fd.git("merge-base", dev, ctx["base"]) == dev,
               "Обновите ветку обычным merge dev и подтвердите head и base")
    fd.require(not record or not record.get("merged"), "Поставка уже интегрирована")
    fd.require(state["base"] != dev or fd.drift(state, fd.queue()[state["id"]], {**ctx, "base": state["base"]}),
               "База и требования прежние. Для дефекта в PR используйте REOPEN")
    if record and record.get("pr"):
        pr = api(f"pulls/{record['pr']}")
        identity(pr, record)
        fd.require(pr["state"] == "open" and not pr.get("merged") and pr["base"]["sha"] == dev
                   and fd.git("merge-base", record["head"], ctx["base"]) == record["head"],
                   "Нужен открытый PR на актуальной dev без переписывания истории")


def verify_local(task, folder):
    ctx = fd.context()
    fd.require(branch_task(ctx["branch"]) == task, "ID не совпадает с веткой")
    fd.require(not fd.git("status", "--porcelain"), "Требуется чистая рабочая копия")
    base, head = fd.git("rev-parse", "origin/dev"), ctx["base"]
    delivered = check_diff(base, head, task)
    extra = {}
    if task.startswith("FM-"):
        state = fd.load(folder / f"{task}.json")
        fd.require(fd.phase(state) == "ACCEPTED" and state["branch"] == ctx["branch"]
                   and state["base"] == base and state["candidate"] == fd.snapshot(),
                   "Нужен принятый снимок этой ветки на актуальной базе dev")
        card = fd.queue()[task]
        fd.require(state["package"]["card"] == card and state["package"]["rules"] == fd.sources(card),
                   "Изменились согласованные требования")
        line, _ = receipts.read(head, task, base, card)
        fd.require(state.get("trailer") == line, "Квитанция не совпадает с ACCEPT")
        extra["trailer"] = line
    return {**extra, "id": task, "branch": ctx["branch"], "base": base, "head": head,
            "tree": fd.git("rev-parse", "HEAD^{tree}"), "entry": delivered}


def identity(pr, record):
    for side, ref in (("base", TARGET), ("head", record["branch"])):
        item = pr[side]
        fd.require(item["repo"]["full_name"] == REPO and item["ref"] == ref,
                   "Другой репозиторий или ветка PR")
    fd.require(pr["head"]["sha"] == record["head"], "Изменился HEAD")
    if "pr" in record:
        fd.require(pr["number"] == record["pr"], "Изменился номер PR")


def open_pr(pr, record):
    identity(pr, record)
    fd.require(pr["base"]["sha"] == record["base"], "Изменилась база dev")
    fd.require(pr["state"] == "open" and not pr["draft"], "PR закрыт или остаётся черновиком")


def publish(record):
    fd.require(remote(TARGET) == record["base"], "Обновите origin/dev и пересмотрите изменения")
    fd.require(remote(record["branch"]) == record["head"], "Сначала отправьте согласованный HEAD ветки")
    query = urlencode({"state": "open", "base": TARGET, "head": "Aleksei-D:" + record["branch"]})
    existing = api("pulls?" + query)
    fd.require(len(existing) <= 1, "Неоднозначный PR")
    if existing:
        pr = existing[0]
    else:
        message = fd.git("log", "-1", "--format=%B")
        title, _, body = message.partition("\n")
        body = "\n".join(line for line in body.splitlines() if not line.startswith(receipts.PREFIX))
        pr = api("pulls", "POST", {"base": TARGET, "head": record["branch"],
                                  "title": title, "body": record["entry"] + "\n\n" + body.strip()})
    open_pr(pr, record)
    return {"pr": pr["number"], "url": pr["html_url"]}


def check_run(record, runs, jobs):
    matches = [r for r in runs if r["path"] == WORKFLOW and r["event"] == "pull_request"
               and r["head_sha"] == record["head"] and r["head_branch"] == record["branch"]
               and r["head_repository"]["full_name"] == REPO
               and any(p["number"] == record["pr"] and p["base"]["sha"] == record["base"]
                       and p["head"]["sha"] == record["head"] for p in r["pull_requests"])]
    fd.require(matches, "Нет запуска CI для текущих PR, HEAD и базы")
    run = max(matches, key=lambda r: r["id"])
    fd.require(run["status"] == "completed" and run["conclusion"] == "success",
               f"CI {run['status']} / {run['conclusion']}: {run['html_url']}")
    checks = jobs(run)
    fd.require(JOBS <= {j["name"] for j in checks}, "Нет всех обязательных проверок")
    fd.require(all(j["run_id"] == run["id"] and j["head_sha"] == record["head"]
                   and j["status"] == "completed" and j["conclusion"] == "success"
                   for j in checks), "Есть незавершённая, пропущенная или упавшая проверка")
    return {"run": run["id"], "attempt": run["run_attempt"], "ci_url": run["html_url"]}


def ci(record):
    endpoint = f"pulls/{record['pr']}"
    open_pr(api(endpoint), record)
    query = urlencode({"head_sha": record["head"], "event": "pull_request", "per_page": 100})
    runs = api("actions/runs?" + query)["workflow_runs"]

    def jobs(run):
        return api(f"actions/runs/{run['id']}/attempts/{run['run_attempt']}/jobs?per_page=100")["jobs"]

    receipt = check_run(record, runs, jobs)
    latest = api(endpoint)
    open_pr(latest, record)
    fd.require(latest["mergeable"] is True and latest["mergeable_state"] == "clean",
               f"GitHub не подтвердил готовность к слиянию: {latest['mergeable_state']}")
    return receipt


def merge(record, number, head):
    fd.require(number == record.get("pr") and head == record["head"], "Нужно разрешение на этот PR и HEAD")
    receipt = ci(record)
    fd.require(record.get("ci") == receipt, "Сменился запуск, заново проверьте CI")
    payload = {"merge_method": "squash", "sha": head}
    if record["id"].startswith("FM-"):
        payload["commit_message"] = record["entry"] + "\n\n" + record["trailer"]
    response = api(f"pulls/{number}/merge", "PUT", payload)
    fd.require(response["merged"], "GitHub не подтвердил слияние")
    return response["sha"]


def sync(record):
    pr = api(f"pulls/{record['pr']}")
    identity(pr, record)
    sha = pr["merge_commit_sha"]
    fd.require(pr["merged"] and sha and record.get("merged", sha) == sha, "Слияние не подтверждено")
    commit = api(f"commits/{sha}")
    fd.require([p["sha"] for p in commit["parents"]] == [record["base"]]
               and commit["commit"]["tree"]["sha"] == record["tree"],
               "Дерево или родитель squash не совпадает")
    if record["id"].startswith("FM-"):
        fd.require(record["trailer"] in commit["commit"]["message"].splitlines(), "Утеряна квитанция squash")
    tip = remote(TARGET)
    if tip != sha:
        fd.require(api(f"compare/{sha}...{tip}")["status"] == "ahead", "Слияние отсутствует в dev")
    # Use the immutable committed journal, even after switching to a newer checkout.
    from check_delivery import entry
    fd.require(entry(fd.document("docs/BACKLOG.md", record["head"]), record["id"]) == record["entry"],
               "Изменилась запись поставки")
    return {"merged": sha, "synced_dev": tip}


def persist(path, state, action):
    state["revision"] += 1
    state["history"].append({"action": action, "at": datetime.now(timezone.utc).isoformat(),
                             "head": state["head"], "pr": state.get("pr"), "ci": state.get("ci")})
    state.pop("checksum", None)
    state["checksum"] = fd.digest(state)
    fd.save(path, state)


def execute(args, folder):
    task = args.task
    fd.require(task and re.fullmatch(TASK, task), "Нужен точный ID")
    path = folder / "integration" / f"{task}.json"
    with fd.locked(folder):
        path.parent.mkdir(exist_ok=True)
        old = fd.load(path) if path.exists() else {}
        action = args.action
        if action == "FINALIZE":
            current = verify_local(task, folder)
            if old and all(old.get(k) == v for k, v in current.items()):
                return old
            fd.require(not old.get("merged"), "Эта поставка уже интегрирована")
            state = dict(current, schema=1, revision=old.get("revision", 0),
                         history=old.get("history", []))
            if old:
                state["history"].append({"previous": {k: v for k, v in old.items() if k != "history"}})
        else:
            fd.require(old, "Сначала FINALIZE")
            state = old
            if action == "SYNC":
                state.update(sync(state))
            else:
                fd.require("merged" not in state, "Слияние уже записано, используйте SYNC")
                fd.require(all(state[k] == v for k, v in verify_local(task, folder).items()),
                           "Сменился кандидат, повторите FINALIZE")
                if action == "PR":
                    fd.require(args.head == state["head"], "Укажите разрешённый --head")
                    state.update(publish(state))
                else:
                    fd.require("pr" in state, "Сначала PR")
                    try:
                        if action == "CI":
                            state["ci"] = ci(state)
                        elif action == "MERGE":
                            state["merged"] = merge(state, args.pr, args.head)
                    except (ValueError, OSError, KeyError, subprocess.TimeoutExpired):
                        if "ci" in state:
                            state.pop("ci")
                            persist(path, state, action + "_UNCONFIRMED")
                        raise
        persist(path, state, action)
        return {k: v for k, v in state.items() if k not in ("checksum", "history")}
