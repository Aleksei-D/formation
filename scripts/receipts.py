"""Portable technical acceptance. No raw owner, review or test messages in Git."""
import json
import re

import feature_delivery as fd

PREFIX = "Formation-Accept: "
TRACKER = "docs/BACKLOG.md"
HASH = r"[0-9a-f]{64}"


def protocol(task):
    return f"docs/delivery/{task}.md"


def requirements(card):
    return fd.digest([card, fd.sources(card)])


def check_index(task):
    path = protocol(task)
    fd.require(fd.git("ls-files", "--error-unmatch", path) == path and
               task in fd.document(path), f"До CANDIDATE добавьте протокол {path}")
    fd.require(not fd.git("diff", "--name-only") and
               not fd.git("ls-files", "--others", "--exclude-standard"), "Подготовьте индекс до CANDIDATE")
    from check_delivery import entry
    entry(fd.document(TRACKER), task)


def make(state):
    task = state["id"]
    check_index(task)
    pkg = state["package"]
    result = dict(id=task, base=state["base"], tree=fd.git("write-tree"),
                  spec=state["spec"], rules=requirements(pkg["card"]),
                  decision=state["approval"]["decision"], acceptance=fd.digest(state["acceptance"]))
    for group in ("tests", "reviews", "verification"):
        result[group] = {key: fd.digest(value["evidence"]) for key, value in state[group].items()}
    return PREFIX + json.dumps(result, sort_keys=True, ensure_ascii=True, separators=(",", ":"))


def read(commit, task, base, card, current=True):
    message = fd.git("log", "-1", "--format=%B", commit)
    lines = [line for line in message.splitlines() if line.startswith(PREFIX)]
    fd.require(len(lines) == 1, f"Нет единственной квитанции {task} в коммите")
    data = json.loads(lines[0][len(PREFIX):])
    fd.require(isinstance(data, dict) and data.get("id") == task and data.get("base") == base
               and data.get("tree") == fd.git("rev-parse", commit + "^{tree}"),
               "Квитанция не соответствует ID, базе или дереву")
    for key in ("spec", "rules", "acceptance"):
        fd.require(re.fullmatch(HASH, data.get(key, "")), f"Квитанция без {key}")
    criteria = {row[0] for row in fd.rows(card["detail"]) if row[0].startswith("AC-")}
    for key, required in (("tests", fd.CHECKS), ("reviews", fd.ROLES), ("verification", criteria)):
        values = data.get(key)
        fd.require(isinstance(values, dict) and values and set(required) <= values.keys()
                   and all(re.fullmatch(HASH, item) for item in values.values()),
                   f"Неполная квитанция {task} — {key}")
    fd.require(task in fd.document(protocol(task), commit), f"Нет протокола {task}")
    if current:
        fd.require(data["rules"] == requirements(card) and data.get("decision") == fd.model_gate(commit),
                   "Устарели требования или решение 1.1")
    return lines[0], data


def dev_ref():
    dev = fd.git("branch", "-r", "--list", "origin/dev", "--format=%(objectname)")
    fd.require(dev or "origin" not in fd.git("remote").splitlines(), "Сначала git fetch origin dev")
    return dev


def integrated(dev, cards, head):
    """Replay the protected dev journal, never a pending entry from the worktree."""
    journal = fd.document(TRACKER, dev)
    receipts = {}
    for task in re.findall(r"^- \*\*(FM-[\d.]+)\*\* .+$", journal, re.M):
        fd.require(task in cards and task not in receipts, f"Проверьте журнал {task}")
        ref = fd.git("log", "--no-merges", "-1", "--format=%H", "-S", f"- **{task}** ",
                     dev, "--", TRACKER)
        fd.require(ref and fd.git("merge-base", ref, head) == ref, f"Обновите ветку от dev для {task}")
        parents = fd.git("log", "-1", "--format=%P", ref).split()
        fd.require(len(parents) == 1, f"Нужна полная история squash для {task}")
        at_merge = fd.document(TRACKER, ref)
        from check_delivery import entry
        fd.require(entry(at_merge, task) == entry(journal, task), f"Изменена запись {task}")
        original = fd.queue(at_merge)[task]
        _, data = read(ref, task, parents[0], original, current=False)
        fd.require(data.get("decision") == fd.model_gate(ref) and data["decision"],
                   f"Нет решения 1.1 для {task}")
        fd.require(fd.document(protocol(task), ref) == fd.document(protocol(task), dev),
                   f"Изменён исходный протокол {task}")
        wanted = requirements(cards[task])
        if wanted != data["rules"]:
            prefix = f"- Перепроверка **{task}** {ref} {wanted} "
            proofs = [line[len(prefix):] for line in journal.splitlines() if line.startswith(prefix)]
            fd.require(len(proofs) == 1 and re.fullmatch(r"DOC-\d{3,}", proofs[0]),
                       f"Нужна перепроверка через DOC — {prefix}<ID документа>")
            proof = proofs[0]
            fd.require(entry(journal, proof) and task in fd.document(protocol(proof), dev),
                       f"Нужен протокол перепроверки {proof}")
        receipts[task] = ref
    return receipts
