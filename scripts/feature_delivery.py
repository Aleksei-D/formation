"""Feature Delivery for Formation. Python 3.12, standard library only."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
from contextlib import contextmanager
from datetime import datetime, timezone

ROOT = Path(__file__).resolve().parents[1]
DOCS = ROOT / "docs"
BACKLOG = DOCS / "BACKLOG.md"
PLAN = DOCS / "mvp_development_plan.md"
ID = r"FM-\d{3}(?:\.\d+)?"
ROLES = ("reviewer", "guardian")
READ = ("NEXT", "STATUS", "RESUME", "RECOVER")
WRITE = ("START", "APPROVE", "CANDIDATE", "TEST", "REVIEW", "FIX",
         "VERIFY", "ACCEPT", "BLOCK", "UNBLOCK", "REOPEN")
INTEGRATE = ("FINALIZE", "PR", "CI", "MERGE", "SYNC")
CHECKS = {"format": "gofmt -l . (нет вывода)", "build": "go build ./...",
          "vet": "go vet ./...", "unit": "go test -count=1 ./...",
          "replay": "Два прогона с одинаковыми входами, сверка журнала и описи"}
MODEL_GATE = "1.1 · нет решения автора о коде локальной модели"


def require(ok, message):
    if not ok:
        raise ValueError(message)


def field(obj, key):
    value = obj.get(key)
    require(isinstance(value, str) and value.strip(), f"Требуется поле {key}")
    return value


def digest(data):
    return hashlib.sha256(json.dumps(data, sort_keys=True).encode()).hexdigest()


def git(*args):
    result = subprocess.run(["git", "--no-optional-locks", *args], cwd=ROOT,
                            capture_output=True, encoding="utf-8", errors="surrogateescape")
    require(result.returncode == 0, result.stderr.strip())
    return result.stdout.rstrip("\n")


def context():
    return {"base": git("rev-parse", "HEAD"), "branch": git("rev-parse", "--abbrev-ref", "HEAD"),
            "worktree": Path(git("rev-parse", "--absolute-git-dir")).name,
            "path": str(ROOT)}


def snapshot():
    # Include staged changes, deletions, binary content and new non-ignored files.
    files = {}
    for name in git("ls-files", "-co", "--exclude-standard", "-z").split("\0"):
        if not name:
            continue
        path = ROOT / name
        if path.is_symlink():
            files[name] = ["link", os.readlink(path)]
        elif path.exists():
            with path.open("rb") as stream:
                files[name] = hashlib.file_digest(stream, "sha256").hexdigest()
        else:
            files[name] = None
    return digest([git("ls-files", "--stage", "-z"), files])


def rows(text):
    for line in text.splitlines():
        if line.startswith("| "):
            yield [s.strip().replace("\\|", "|") for s in re.split(r"(?<!\\)\|", line)[1:-1]]


def queue():
    text = BACKLOG.read_text(encoding="utf-8")
    cards = {}
    for row in rows(text):
        if not row[0].startswith("FM-"):
            continue
        task, step, after, outcome, sources = row
        require(re.fullmatch(ID, task) and task not in cards, f"Неверный или повторный ID {task}")
        deps = re.findall(ID, after)
        require((deps or after == "Решение 1.1") and all(d in cards for d in deps),
                f"Проверьте зависимости {task}")
        section = re.search(rf"^### {re.escape(task)} · .*?(?=^## |\Z|^### )", text, re.M | re.S)
        detail = section[0].strip() if section else ""
        cards[task] = dict(step=step, after=deps, outcome=outcome, sources=sources, detail=detail)
    require(cards, "Бэклог пуст")
    return cards


def steps():
    matches = re.findall(r"^- \[([ xX])\] \*\*(\d+\.\d+)\*\*", PLAN.read_text(encoding="utf-8"), re.M)
    return {step: flag.lower() == "x" for flag, step in matches}


def sources(card):
    names = {"mvp_specification", "mvp_balance", "mvp_technical_design",
             "10_system_requirements", "mvp_cases"}
    names.update(re.findall(r"\[\[([^|#\]]+)", card["sources"] + card["detail"]))
    hashes = {}
    for name in sorted(names):
        paths = [p for folder in ("gdd", "balance") for p in (DOCS / folder).rglob(name + ".md")]
        require(len(paths) == 1, f"Неоднозначный источник {name}")
        hashes[paths[0].relative_to(ROOT).as_posix()] = digest(paths[0].read_text(encoding="utf-8"))
    return hashes


def package(task, card, data):
    criteria = {row[0]: " → ".join(row[1:]) for row in rows(card["detail"]) if row[0].startswith("AC-")}
    extra, checks = data.get("criteria", {}), data.get("checks", {})
    for group, defaults in [(extra, criteria), (checks, CHECKS)]:
        require(isinstance(group, dict) and not defaults.keys() & group.keys(),
                "Нельзя заменить штатные критерии или проверки")
        for name in group:
            require(name.strip(), "Пустой ID")
            field(group, name)
    criteria.update(extra)
    require(criteria, "Раскройте карточку и укажите критерии в --input")
    for key in ("plan", "scope", "risks"):
        if task != "FM-001" or key in data:
            field(data, key)
    return {"id": task, "mode": "CRITICAL", "card": card, "rules": sources(card),
            "criteria": criteria, "checks": CHECKS | checks,
            "scope": data.get("scope", "Локальная опись и однократная выдача, без смен и приложения"),
            "plan": data.get("plan", "Согласовать формат описи и повтор жеребьёвки. "
                             "Подготовить примеры AC-01–05, реализовать выдачу, сверить два прогона."),
            "risks": data.get("risks", "Двойная выдача, неравная жеребьёвка, смешение касс")}


def state_root():
    return Path(git("rev-parse", "--path-format=absolute", "--git-common-dir")).parent / ".pipeline"


@contextmanager
def locked(folder):
    require(not folder.is_symlink(), "Недопустимая ссылка .pipeline")
    require(subprocess.run(["git", "check-ignore", "-q", ".pipeline/probe.json"],
                           cwd=folder.parent).returncode == 0, "Добавьте .pipeline/ в .gitignore")
    folder.mkdir(exist_ok=True)
    lock = folder / "write.lock"
    lock.touch(exist_ok=False)
    try:
        yield
    finally:
        lock.unlink()


def save(path, state):
    temp = None
    try:
        with tempfile.NamedTemporaryFile("w", encoding="utf-8", dir=path.parent, delete=False) as f:
            temp = Path(f.name)
            json.dump(state, f, ensure_ascii=False, indent=2)
            f.flush()
            os.fsync(f.fileno())
        os.replace(temp, path)
    finally:
        if temp:
            temp.unlink(missing_ok=True)


def load(path):
    record = json.loads(path.read_text(encoding="utf-8"))
    require(isinstance(record, dict) and record.get("schema") == 1 and record.get("id") == path.stem,
            f"Неподдерживаемая запись {path.name}")
    require(record.get("checksum") == digest({k: v for k, v in record.items() if k != "checksum"}),
            f"Повреждена запись {path.name}, сверьте с протоколом")
    return record


def passed(results, required):
    return all(results.get(k, {}).get("status") == "PASS" for k in required)


def phase(s):
    if s.get("block"):
        return "BLOCKED"
    if "approval" not in s:
        return "AWAITING_APPROVAL"
    if "candidate" not in s:
        return "IMPLEMENTATION"
    if s.get("fixing"):
        return "FIXING"
    if not passed(s.get("tests", {}), s["package"]["checks"]):
        return "TEST"
    reviews = s.get("reviews", {})
    if s["findings"] and all(f["role"] in reviews for f in s["findings"].values()):
        return "BLOCKED" if s["rounds"] >= 3 else "FIX"
    if any(reviews.get(role, {}).get("status") != "PASS" for role in ROLES):
        return "REVIEW"
    if not passed(s.get("verification", {}), s["package"]["criteria"]):
        return "VERIFY"
    return "ACCEPTED" if s.get("acceptance") else "READY_FOR_ACCEPT"


def blockers(task, cards, states, flags):
    card = cards[task]
    reasons = []
    if not flags.get("1.1"):
        reasons.append(MODEL_GATE)
    for key, done in flags.items():
        if key == card["step"]:
            break
        if key != "1.1" and not done:
            reasons.append(f"Не завершён шаг {key}")
    else:
        reasons.append("Шаг отсутствует в плане")
    for dep in card["after"]:
        if dep not in states or phase(states[dep]) != "ACCEPTED":
            reasons.append(f"Нет подтверждённой приёмки {dep}")
        elif states[dep]["package"]["card"] != cards[dep] or states[dep]["package"]["rules"] != sources(cards[dep]):
            reasons.append(f"Изменились требования принятой зависимости {dep}")
    return reasons


def drift(s, card, ctx):
    problems = []
    if not card or s["package"]["card"] != card or s["package"]["rules"] != sources(card):
        problems.append("Изменились требования")
    for key in ("base", "branch", "worktree"):
        if key == "base" and s.get("repair_head") == ctx[key]:
            continue
        if s[key] != ctx[key]:
            problems.append(f"Изменился {key}")
    return problems


def results(data, required):
    values = data.get("results")
    require(isinstance(values, dict) and values.keys() == required.keys(),
            "Требуется полный набор результатов: " + ", ".join(required))
    for value in values.values():
        require(isinstance(value, dict) and value.get("status") in ("PASS", "FAIL", "NOT_RUN", "UNAVAILABLE"),
                "Некорректный результат")
        field(value, "evidence")
    return values


def review(s, data):
    role = field(data, "role")
    require(role in ROLES, "Неизвестная роль")
    findings = data.get("findings", {})
    resolved = data.get("resolved", [])
    require(isinstance(findings, dict) and isinstance(resolved, list), "Проверьте замечания")
    require(data.get("status") == ("FAIL" if findings else "PASS"), "Статус противоречит замечаниям")
    field(data, "evidence")
    for key in resolved:
        require(s["findings"].get(key, {}).get("role") == role and key not in findings,
                "Закрыть замечание может только исходная роль")
        del s["findings"][key]
    for key in findings:
        require(key.strip() and s["findings"].get(key, {}).get("role", role) == role, "Конфликт ID")
        s["findings"][key] = {"role": role, "reason": field(findings, key)}
    s.setdefault("reviews", {})[role] = data
    s.pop("verification", None)


def advance(s, action, data):
    if action == "BLOCK":
        s["block"] = field(data, "evidence")
        return
    if action == "UNBLOCK":
        require(s.get("block"), "Нет ручной блокировки")
        field(data, "evidence")
        del s["block"]
        return
    require(not s.get("block"), "Устраните причину BLOCK")
    stage = phase(s)
    if action == "APPROVE":
        require(stage == "AWAITING_APPROVAL" and data.get("spec") == s["spec"],
                "Согласование не относится к текущей редакции")
        field(data, "decision")
        field(data, "evidence")
        s["approval"] = data
        # The owner's decision and planning notes can change after START.
        # Only work performed after approval may be registered as a candidate.
        s["approved_snapshot"] = snapshot()
        return
    require("approval" in s, "Требуется APPROVE")
    require(stage != "BLOCKED", "Исчерпан лимит исправлений")
    current = snapshot()
    if action == "CANDIDATE":
        require(not s["findings"] or s.get("fixing"), "Для открытых замечаний сначала FIX")
        require(current not in (s.get("candidate"), s["approved_snapshot"]), "Снимок не изменился")
        s["candidate"] = current
        for key in ("tests", "reviews", "verification", "fixing"):
            s.pop(key, None)
        return
    require(current == s.get("candidate") == data.get("candidate"), "Требуется актуальный CANDIDATE")
    require(not s.get("fixing"), "Продолжите начатое исправление и сохраните CANDIDATE")
    if action == "TEST":
        s["tests"] = results(data, s["package"]["checks"])
        s.pop("reviews", None)
        s.pop("verification", None)
    elif action == "REVIEW":
        require(passed(s.get("tests", {}), s["package"]["checks"]), "Сначала успешный TEST")
        review(s, data)
    elif action == "FIX":
        require(stage == "FIX", "Нет открытых замечаний для FIX")
        s["fixing"] = field(data, "evidence")
        s["rounds"] += 1
    elif action == "VERIFY":
        require(stage in ("VERIFY", "READY_FOR_ACCEPT"), "Сначала независимое ревью без блокеров")
        s["verification"] = results(data, s["package"]["criteria"])
    elif action == "ACCEPT":
        require(stage == "READY_FOR_ACCEPT", "Не выполнены условия приёмки")
        s["acceptance"] = field(data, "evidence")


def update(args, cards, states, flags, ctx, data):
    task, action = args.task, args.action
    card = cards[task]
    s = states.get(task, {})
    require(args.revision == s.get("revision", 0), "Устаревшая revision, перечитайте STATUS")
    require(not s or phase(s) != "ACCEPTED" or action == "REOPEN",
            "Приёмка сохранена. Для новой работы используйте новый ID")
    reasons = blockers(task, cards, states, flags)
    if action == "REOPEN":
        require(s and phase(s) == "ACCEPTED" and s["rounds"] < 3, "Нет допуска к повторному циклу")
        require(not reasons and all(phase(other) == "ACCEPTED" for other in states.values()),
                "Проверьте зависимости и активные задачи")
        import integration
        record = load(state_root() / "integration" / f"{task}.json")
        require("pr" in record and "merged" not in record, "Нужен открытый PR")
        require(record["head"] == ctx["base"] == data.get("head") and record["base"] == s["base"]
                and s["branch"] == ctx["branch"] and s["worktree"] == ctx["worktree"]
                and snapshot() == s["candidate"], "Вернитесь к проверенному кандидату")
        integration.open_pr(integration.api(f"pulls/{record['pr']}"), record)
        s["repair_head"] = record["head"]
        require(not drift(s, card, ctx), "Пересмотрите требования")
        s["history"].append({"previous": {k: v for k, v in s.items() if k != "history"}})
        s["fixing"] = field(data, "evidence")
        s["rounds"] += 1
        del s["acceptance"]
    elif action == "START":
        require(not s.get("block"), "Сначала устраните ручную блокировку")
        require(all(phase(other) == "ACCEPTED" or key == task for key, other in states.items()),
                "Есть незавершённая задача, проверьте STATUS")
        require(not flags.get(card["step"]), "Шаг уже закрыт, сверьте журнал")
        require(not reasons or (reasons == [MODEL_GATE] and task == "FM-001"),
                " / ".join(reasons))
        pkg = package(task, card, data)
        spec = digest(pkg)
        if s and s["spec"] == spec and not drift(s, card, ctx):
            return s
        if s:
            s["history"].append({"previous": {k: v for k, v in s.items() if k != "history"}})
        s = dict(schema=1, id=task, revision=args.revision, step=card["step"], **ctx,
                 initial=snapshot(), package=pkg, spec=spec, history=s.get("history", []),
                 findings=s.get("findings", {}), rounds=s.get("rounds", 0))
    else:
        require(s, "Сначала выполните START")
        if action not in ("BLOCK", "UNBLOCK"):
            reasons += drift(s, card, ctx)
            require(not reasons, " / ".join(reasons))
        advance(s, action, data)
    s["revision"] += 1
    s["history"].append({"action": action, "at": datetime.now(timezone.utc).isoformat(),
                         "revision": s["revision"], "candidate": s.get("candidate"), "data": data})
    s.pop("checksum", None)
    s["checksum"] = digest(s)
    save(state_root() / (task + ".json"), s)
    return s


def describe(s, cards, states, flags, ctx):
    task = s["id"]
    stage = phase(s)
    problems = drift(s, cards.get(task), ctx)
    if stage != "ACCEPTED":
        if task in cards:
            problems += blockers(task, cards, states, flags)
        if s.get("candidate") and s["candidate"] != snapshot():
            problems.append("Снимок изменился, необходим CANDIDATE")
        if s.get("block"):
            problems.append(s["block"])
        if stage == "BLOCKED" and not s.get("block"):
            problems.append("Три цикла исправлений, требуется разбор с владельцем")
    report = {k: v for k, v in s.items() if k not in ("checksum", "history")}
    if problems and stage != "ACCEPTED":
        if s.get("approval"):
            report["approval_valid"] = False
        if stage not in ("AWAITING_APPROVAL", "BLOCKED"):
            stage = "BLOCKED" if not s.get("fixing") else "FIXING"
    return {**report,
            "phase": stage, "issues": problems, "observed": ctx,
            "next": problems[0] if problems else {
                "AWAITING_APPROVAL": "Согласовать показанную редакцию",
                "IMPLEMENTATION": "Реализация в разрешённых границах, затем CANDIDATE",
                "FIXING": "Продолжить открытый цикл исправлений",
                "READY_FOR_ACCEPT": "ACCEPT", "ACCEPTED": "Сверить протокол и родительский шаг"
            }.get(stage, stage),
            "open_criteria": [key for key in s["package"]["criteria"]
                              if (problems and stage != "ACCEPTED") or
                              s.get("verification", {}).get(key, {}).get("status") != "PASS"]}


def run(args, folder):
    cards, flags, ctx = queue(), steps(), context()
    states, errors = {}, []
    for path in sorted(folder.glob("*.json")):
        try:
            require(path.stem in cards, f"Неизвестная запись {path.name}")
            states[path.stem] = load(path)
        except (ValueError, OSError) as exc:
            errors.append(f"{path.name}: {exc}")
    task, action = args.task, args.action
    if action == "RECOVER":
        require(task == "SCAN", "Используйте RECOVER SCAN")
        task = None
    if action in ("STATUS", "RECOVER") and not task:
        return {"tasks": [describe(s, cards, states, flags, ctx) for s in states.values()],
                "errors": errors, "locked": (folder / "write.lock").exists(), "observed": ctx}
    require(not errors, " / ".join(errors))
    if action == "NEXT":
        require(not task, "NEXT не принимает ID")
        for s in states.values():
            if phase(s) != "ACCEPTED":
                return describe(s, cards, states, flags, ctx)
        for key, card in cards.items():
            if not flags.get(card["step"]) and key not in states:
                reasons = blockers(key, cards, states, flags)
                return {"id": key, "card": card, "issues": reasons, "observed": ctx,
                        "next": reasons[0] if reasons else "START " + key}
        return {"next": "Сверьте журнал и подготовьте следующую часть очереди"}
    require(task in cards, "Неизвестный ID, проверьте docs/BACKLOG.md")
    if action in READ:
        if task not in states:
            require(action == "STATUS", "Нет записи для RESUME")
            return {"id": task, "phase": "BACKLOG", "card": cards[task],
                    "issues": blockers(task, cards, states, flags)}
        return describe(states[task], cards, states, flags, ctx)
    data = {}
    if args.input:
        data = json.loads(sys.stdin.read() if args.input == "-" else
                          Path(args.input).read_text(encoding="utf-8-sig"))
        require(isinstance(data, dict), "На входе ожидается объект JSON")
    s = update(args, cards, states, flags, ctx, data)
    return describe(s, cards, states, flags, ctx)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", type=str.upper, choices=READ + WRITE + INTEGRATE)
    parser.add_argument("task", nargs="?", type=str.upper)
    parser.add_argument("--revision", type=int, default=0)
    parser.add_argument("--input")
    parser.add_argument("--head", help="Точный SHA для PR или MERGE")
    parser.add_argument("--pr", type=int, help="Номер PR для MERGE")
    args = parser.parse_args()
    folder = state_root()
    if args.action == "STATUS" and args.task and re.fullmatch(r"FD-\d{2}", args.task):
        return load(folder / "integration" / f"{args.task}.json")
    if args.action in INTEGRATE:
        import integration
        return integration.execute(args, folder)
    if args.action in READ:
        return run(args, folder)
    with locked(folder):
        return run(args, folder)


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    try:
        print(json.dumps(main(), ensure_ascii=False, indent=2))
    except (ValueError, KeyError, OSError, TypeError, subprocess.TimeoutExpired) as error:
        print(json.dumps({"error": str(error)}, ensure_ascii=False))
        sys.exit(1)
