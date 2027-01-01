"""Read-only policy checks for the PR merge tree and both long-lived branches."""
import json
import os
from pathlib import Path
import re
import tomllib

import feature_delivery as fd

TASK = rf"(?:FD-\d{{2}}|{fd.ID})"
TRACKER = "docs/BACKLOG.md"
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
    delivered = entry(fd.git("show", f"{head}:{TRACKER}"), task)
    fd.require(delivered not in before.splitlines(), "Запись поставки не обновлена")
    changed = fd.git("diff", "--name-only", base, head, "--").splitlines()
    if task == "FD-07":
        allowed = ("AGENTS.md", "PIPELINE.md", "README.md", TRACKER, "docs/feature_delivery_plan.md")
        fd.require(all(p in allowed or p.startswith((".agents/skills/", ".github/", "scripts/"))
                       for p in changed), "FD-07 охватывает только инструменты доставки")
    elif task.startswith("FM-"):
        fd.require(task in fd.queue() and fd.steps().get("1.1"), "Проверьте карточку и решение 1.1")
    else:
        raise ValueError("Для следующего этапа сначала определите его границы")
    return delivered


def check_repository():
    cards = fd.queue()
    for task, card in cards.items():
        fd.require(card["step"] in fd.steps(), f"Для {task} не найден шаг")
        fd.sources(card)
    rules = json.loads((fd.ROOT / ".github/dev-ruleset.json").read_text(encoding="utf-8"))
    checks = next(r["parameters"] for r in rules["rules"] if r["type"] == "required_status_checks")
    fd.require({c["context"] for c in checks["required_status_checks"]} == JOBS, "Не совпадают проверки")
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
        return
    fd.require(pr["base"]["ref"] == "dev", "Неизвестная база")
    task = branch_task(pr["head"]["ref"])
    print(check_diff(pr["base"]["sha"], pr["head"]["sha"], task))


if __name__ == "__main__":
    check_repository()
    if os.environ.get("GITHUB_EVENT_NAME") == "pull_request":
        check_pr(json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_text(encoding="utf-8"))["pull_request"])
