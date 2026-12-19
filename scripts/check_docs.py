#!/usr/bin/env python3
"""Verify repository documentation links, BR-* traceability, and harness consistency."""

from __future__ import annotations

import pathlib
import re
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent

DOC_FILES = [
    ROOT / "AGENTS.md",
    ROOT / "README.md",
    *sorted((ROOT / "docs").glob("*.md")),
    *sorted((ROOT / ".agents" / "skills").rglob("*.md")),
]

OPERATIONAL_SCAN_FILES = [
    ROOT / "AGENTS.md",
    ROOT / "README.md",
    ROOT / "Makefile",
    *sorted((ROOT / "docs").glob("*.md")),
    *sorted((ROOT / ".agents" / "skills").rglob("*.md")),
    *sorted((ROOT / ".github").rglob("*.yml")),
]

ALLOWED_STATUSES = {"VERIFIED", "PARTIAL", "UNTESTED", "PLANNED"}
FORBIDDEN_PATH_PATTERNS = ("/mnt/c/", "/Users/", "/path/to/", "/home/")


def is_git_ignored(path: pathlib.Path) -> bool:
    if not (ROOT / ".git").exists():
        return False
    try:
        rel = path.relative_to(ROOT)
    except ValueError:
        return False
    res = subprocess.run(
        ["git", "check-ignore", "-q", str(rel)],
        cwd=ROOT,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        check=False,
    )
    return res.returncode == 0


def check_links(errors: list[str]) -> None:
    link_re = re.compile(r"\[[^\]]+\]\(([^)#]+)(?:#[^)]+)?\)")
    for md in DOC_FILES:
        text = md.read_text(encoding="utf-8")
        for match in link_re.finditer(text):
            target = match.group(1).strip()
            if target.startswith(("http://", "https://", "file://", "mailto:")):
                continue
            resolved = (md.parent / target).resolve()
            if not resolved.exists():
                errors.append(f"{md.relative_to(ROOT)}: broken relative link -> {target}")
            elif is_git_ignored(resolved):
                errors.append(f"{md.relative_to(ROOT)}: relative link targets gitignored path -> {target}")


def check_no_external_paths(errors: list[str]) -> None:
    for path in OPERATIONAL_SCAN_FILES:
        text = path.read_text(encoding="utf-8")
        for idx, line in enumerate(text.splitlines(), 1):
            for pat in FORBIDDEN_PATH_PATTERNS:
                if pat in line:
                    errors.append(
                        f"{path.relative_to(ROOT)}:{idx}: forbidden external/machine path {pat!r}"
                    )


def check_required_fixtures(errors: list[str]) -> None:
    for rel in ("db/tests/03_kiem_thu.sql", "db/fixtures/seed.sql"):
        if not (ROOT / rel).is_file():
            errors.append(f"missing imported verification fixture: {rel}")


def check_json_decoding_consistency(errors: list[str]) -> None:
    targets = [
        ROOT / "AGENTS.md",
        ROOT / "docs" / "api-contracts.md",
        ROOT / ".agents" / "skills" / "api-extension" / "SKILL.md",
        ROOT / ".agents" / "skills" / "go-best-practices" / "SKILL.md",
        ROOT / ".agents" / "skills" / "go-best-practices" / "references" / "patterns.md",
    ]
    for path in targets:
        text = path.read_text(encoding="utf-8")
        for idx, line in enumerate(text.splitlines(), 1):
            if "ShouldBindJSON" in line and "never" not in line.lower() and "do not" not in line.lower() and "avoid" not in line.lower():
                errors.append(
                    f"{path.relative_to(ROOT)}:{idx}: unexpected ShouldBindJSON guidance (must use httpx.DecodeStrictJSON)"
                )


def collect_go_test_names() -> set[str]:
    names: set[str] = set()
    func_re = re.compile(r"^func\s+(Test[A-Za-z0-9_]+)\s*\(", re.MULTILINE)
    for test_file in (ROOT / "internal").rglob("*_test.go"):
        names.update(func_re.findall(test_file.read_text(encoding="utf-8")))
    return names


def collect_sql_blocks() -> set[str]:
    sql_path = ROOT / "db" / "tests" / "03_kiem_thu.sql"
    if not sql_path.is_file():
        return set()
    block_re = re.compile(r"DO\s+(\$[a-z_]+\$)")
    return set(block_re.findall(sql_path.read_text(encoding="utf-8")))


def check_business_rules(errors: list[str]) -> None:
    br_path = ROOT / "docs" / "business-rules.md"
    text = br_path.read_text(encoding="utf-8")
    go_tests = collect_go_test_names()
    sql_blocks = collect_sql_blocks()

    seen_ids: set[str] = set()
    row_re = re.compile(r"^\|\s*`(BR-[A-Z0-9-]+)`\s*\|(.+)$")
    test_re = re.compile(r"\b(Test[A-Za-z0-9_]+)\b")
    sql_block_re = re.compile(r"(\$[a-z_]+\$)")

    for idx, line in enumerate(text.splitlines(), 1):
        m = row_re.match(line)
        if not m:
            continue
        br_id = m.group(1)
        if br_id in seen_ids:
            errors.append(f"docs/business-rules.md:{idx}: duplicate rule ID {br_id}")
        seen_ids.add(br_id)

        cols = [c.strip() for c in line.strip().strip("|").split("|")]
        if len(cols) < 6:
            errors.append(
                f"docs/business-rules.md:{idx}: rule {br_id} expected 6 table columns (Rule ID | Rule | Enforcement | Codes | Status | Regression Tests)"
            )
            continue

        status_col = cols[4].strip("` ")
        tests_col = cols[5]
        if status_col not in ALLOWED_STATUSES:
            errors.append(
                f"docs/business-rules.md:{idx}: rule {br_id} has invalid status {status_col!r}; expected one of {sorted(ALLOWED_STATUSES)}"
            )
            continue

        cited_go_tests = test_re.findall(tests_col)
        cited_sql_blocks = sql_block_re.findall(tests_col)

        for t_name in cited_go_tests:
            if t_name not in go_tests:
                errors.append(
                    f"docs/business-rules.md:{idx}: rule {br_id} cites missing Go test {t_name}"
                )
        for blk in cited_sql_blocks:
            if blk not in sql_blocks:
                errors.append(
                    f"docs/business-rules.md:{idx}: rule {br_id} cites missing SQL block {blk}"
                )

        if status_col == "VERIFIED" and not cited_go_tests and not cited_sql_blocks:
            errors.append(
                f"docs/business-rules.md:{idx}: VERIFIED rule {br_id} must cite at least one concrete Go test or SQL regression block"
            )

    if not seen_ids:
        errors.append("docs/business-rules.md: no BR-* rules found")


def main() -> int:
    errors: list[str] = []
    check_links(errors)
    check_no_external_paths(errors)
    check_required_fixtures(errors)
    check_json_decoding_consistency(errors)
    check_business_rules(errors)

    if errors:
        for err in errors:
            print(f"ERROR: {err}", file=sys.stderr)
        return 1

    print(f"docs-check passed ({len(DOC_FILES)} markdown files checked).")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
