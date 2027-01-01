"""Read-only policy checks for the PR merge tree and both long-lived branches."""
import json
import os
from pathlib import Path
import re
import tomllib

import feature_delivery as fd
import receipts
from receipts import TRACKER

SERVICE = r"(?:FD-\d{2}(?:\.\d+)?|DOC-\d{3,})"
TASK = rf"(?:{SERVICE}|{fd.ID})"
JOBS = {"Delivery tests", "Delivery policy"}


def branch_task(branch):
    match = re.fullmatch(rf"codex/({TASK})(?:-[a-z0-9-]+)?", branch, re.I)
    fd.require(match, "Используйте codex/<ID>-<slug>")
    return match[1].upper()


def entry(text, task):
    prefix = f"- **{task}** "
    entries = [line for line in text.splitlines() if line.startswith(prefix)]
    fd.require(len(entries) == 1 and entries[0][len(prefix):].strip(),
               f"Нужна одна запись поставки {task} в {TRACKER}")
    return entries[0]


def check_diff(base, head, task):
    for sha in (base, head):
        fd.require(re.fullmatch("[0-9a-f]{40}", sha), "Некорректная ревизия")
    fd.require(base != head and fd.git("merge-base", base, head) == base, "Обновите базу dev")
    before = fd.git("show", f"{base}:{TRACKER}")
    after = fd.document(TRACKER, head)
    delivered = entry(after, task)

    def entries(text):
        return [line for line in text.splitlines() if re.match(rf"^- \*\*{TASK}\*\* ", line)]
    fd.require(not any(line.startswith(f"- **{task}** ") for line in entries(before))
               and entries(before) == [line for line in entries(after) if line != delivered],
               "Одна новая поставка на PR, старые записи неизменны")
    changed = fd.git("diff", "--no-renames", "--name-only", "-z", base, head, "--").strip("\0").split("\0")
    fd.require(all(not p.startswith("docs/delivery/") or p == receipts.protocol(task)
                   for p in changed), "Нельзя менять протокол другой поставки")
    previous = [line for line in before.splitlines() if line.startswith("- Перепроверка **")]
    proofs = [line for line in after.splitlines() if line.startswith("- Перепроверка **")]
    fd.require(all(line in proofs for line in previous), "Сохраните историю перепроверок")
    for line in set(proofs) - set(previous):
        match = re.fullmatch(rf"- Перепроверка \*\*({fd.ID})\*\* ([a-f0-9]{{40}}) ([a-f0-9]{{64}}) (DOC-\d{{3,}})", line)
        fd.require(match and match[4] == task and receipts.protocol(task) in changed and
                   match[1] in fd.document(receipts.protocol(task), head),
                   "Перепроверка требует отдельный DOC с протоколом")
    if task.startswith("FD-"):
        allowed = ("AGENTS.md", "PIPELINE.md", "README.md", TRACKER, "docs/feature_delivery_plan.md")
        fd.require(all(p in allowed or re.fullmatch(
            r"(?:\.agents/skills/.+\.md|\.codex/agents/[\w-]+\.toml|\.github/(?:workflows/[\w.-]+\.ya?ml|"
            r"[\w-]+-ruleset\.json)|scripts/[\w-]+\.py)", p) for p in changed),
            "FD охватывает только инструменты доставки")
    elif task.startswith("DOC-"):
        fd.require(all(p in ("README.md", "AGENTS.md", "PIPELINE.md") or
                       (p.startswith("docs/") and p.endswith(".md")) for p in changed),
                   "DOC охватывает только документацию")
        gate = fd.model_gate(head)
        if gate and gate != fd.model_gate(base):
            fd.require(gate == task, "Допуск 1.1 должен ссылаться на этот DOC")
        cards = fd.queue(after)
        done = receipts.integrated(head, cards, head)
        flags = fd.steps(fd.document("docs/mvp_development_plan.md", head))
        fd.require(all(key in done for key, card in cards.items() if flags.get(card["step"])),
                   "Для отметки шага нужны все поставки в dev")
    elif task.startswith("FM-"):
        fd.require(not any(p.startswith((".github/", "scripts/", ".codex/", ".agents/"))
                           or p in ("AGENTS.md", "PIPELINE.md")
                           or (p.startswith("docs/") and p not in (TRACKER, receipts.protocol(task)))
                           for p in changed),
                   "Инструменты и решение 1.1 поставляются отдельно")
        cards = fd.queue(before)
        fd.require(task in cards and fd.queue(after) == cards, "Карточки меняются через DOC")
        fd.require(fd.model_gate(base) and fd.model_gate(base) == fd.model_gate(head),
                   "Сначала интегрируйте решение 1.1 через DOC")
        known = receipts.integrated(base, cards, head)
        flags = fd.steps(fd.document("docs/mvp_development_plan.md", base))
        reasons = fd.blockers(task, cards, {}, flags, known)
        fd.require(not flags.get(cards[task]["step"]) and not reasons, "Проверьте шаг и зависимости " + str(reasons))
        fd.require(receipts.protocol(task) in changed, "Нет протокола в поставке")
        receipts.read(head, task, base, cards[task])
    else:
        raise ValueError("Для следующего этапа сначала определите его границы")
    return delivered


def check_repository():
    fd.model_gate()
    cards = fd.queue()
    for task, card in cards.items():
        fd.require(card["step"] in fd.steps(), f"Для {task} не найден шаг")
        fd.sources(card)
    for branch, method in (("dev", "squash"), ("main", "merge")):
        rules = json.loads((fd.ROOT / f".github/{branch}-ruleset.json").read_text(encoding="utf-8"))
        config = {r["type"]: r.get("parameters") for r in rules["rules"]}
        checks = config["required_status_checks"]
        fd.require(rules["conditions"]["ref_name"]["include"] == [f"refs/heads/{branch}"] and
                   rules["enforcement"] == "active" and not rules["bypass_actors"] and
                   {"deletion", "non_fast_forward"} <= config.keys() and
                   config["pull_request"]["allowed_merge_methods"] == [method] and
                   checks["strict_required_status_checks_policy"] == (branch == "dev") and
                   {(c["context"], c["integration_id"]) for c in checks["required_status_checks"]}
                   == {(job, 15368) for job in JOBS}, f"Проверьте защиту {branch}")
    for path in (fd.ROOT / ".codex/agents").glob("*.toml"):
        fd.require(tomllib.loads(path.read_text(encoding="utf-8"))["name"] == path.stem, path.name)
    for path in (fd.ROOT / ".agents/skills").glob("*/SKILL.md"):
        text = path.read_text(encoding="utf-8")
        fd.require(f"\nname: {path.parent.name}\n" in text, path.name)
        for link in re.findall(r"\]\(([^)]+)\)", text):
            fd.require((path.parent / link).is_file(), f"Нет ссылки {link} в {path}")
    for path in fd.git("ls-files", "-z").split("\0"):
        fd.require(not path.startswith((".pipeline/", ".tmp/", "docs/.obsidian/", ".worktrees/")),
                   f"Локальный файл в Git: {path}")
    print(f"Проверено карточек: {len(cards)}")


def check_pr(pr):
    if pr["base"]["ref"] == "main":
        fd.require(pr["head"]["ref"] == "dev" and pr["head"]["repo"]["id"] == pr["base"]["repo"]["id"],
                   "Перенос в main только из dev этого репозитория")
        receipts.integrated(pr["head"]["sha"], fd.queue(), pr["head"]["sha"])
        return
    fd.require(pr["base"]["ref"] == "dev", "Неизвестная база")
    fd.require(pr["head"]["repo"]["id"] == pr["base"]["repo"]["id"], "Нужна ветка этого репозитория")
    task = branch_task(pr["head"]["ref"])
    print(check_diff(pr["base"]["sha"], pr["head"]["sha"], task))


if __name__ == "__main__":
    check_repository()
    if os.environ.get("GITHUB_EVENT_NAME") == "pull_request":
        check_pr(json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_text(encoding="utf-8"))["pull_request"])
    elif os.environ.get("GITHUB_EVENT_NAME") == "push":
        ref = fd.git("rev-parse", "HEAD")
        receipts.integrated(ref, fd.queue(), ref)
