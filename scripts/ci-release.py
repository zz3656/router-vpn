#!/usr/bin/env python3
"""计算下一次发布版本和分类 Release Notes，供 GitHub Actions 使用。

版本规则（基于上一个 vX.Y.Z tag 以来的 commit）：
- 破坏性变更（BREAKING CHANGE / 类型后带 ! / 提到“破坏性”）：major +1
- 新增功能（feat: 或包含 新增/增加/支持、add/feature 等）：minor +1
- 修复（fix:）：patch +1
- 仅 docs:/chore:/test: 等非 feat/fix 提交（且无破坏性变更）：不发版（skip=true，internal/app/version.go 不变），
  这些提交留到下一次 feat/fix 发布时一起写入 Release Notes。

生成的 Release Notes 只包含有内容的分类（破坏性变更 / 新增与更新 / 修复内容 / 其他更新）；
没有变更的分类不会写入。提交正文中的逐条说明会作为次级条目一并写入，因此面向用户的提交
应带中文正文，写清修复、更新或解决的问题。
"""
import argparse
import os
import re
import subprocess
import sys
from pathlib import Path

SEMVER_RE = re.compile(r"^v(\d+)\.(\d+)\.(\d+)$")
VERSION_GO_RE = re.compile(r'var version = "(\d+\.\d+\.\d+)"')
# 只有这些类别的提交才触发自动发版；docs/chore 等“其他更新”单独推送时不发版。
RELEASE_CATEGORIES = {"breaking", "feat", "fix"}


def git(*args):
    return subprocess.check_output(["git", *args], text=True)


def latest_release_tag():
    tags = git("tag", "--list", "v*.*.*", "--sort=-v:refname").splitlines()
    for tag in tags:
        if SEMVER_RE.match(tag.strip()):
            return tag.strip()
    return ""


def base_version_from_go():
    text = Path("internal/app/version.go").read_text(encoding="utf-8")
    m = VERSION_GO_RE.search(text)
    if not m:
        raise SystemExit("internal/app/version.go 中找不到 var version = \"x.y.z\"")
    return m.group(1)


def classify(subject, body):
    full = subject + "\n" + body
    m = re.match(r"^([A-Za-z]+)(?:\([^)]*\))?(!)?:\s*(.+)$", subject.strip())
    if m:
        typ = m.group(1).lower()
        desc = m.group(3).strip()
        # docs/chore/test 等文档与工程类提交即使正文提到关键词也不按 MAJOR 处理，只有类型后缀 `!` 才算。
        doc_like = typ in {"docs", "chore", "test", "ci", "build", "style"}
        breaking = bool(m.group(2)) or (
            not doc_like
            and (
                bool(re.search(r"BREAKING[ -]CHANGE", full, re.I))
                or bool(re.search(r"破坏性(?:变更|更新|改动|变化|修改|调整|升级)", full))
            )
        )
    else:
        desc = subject.strip()
        low = desc.lower()
        breaking = bool(re.search(r"BREAKING[ -]CHANGE", full, re.I)) or bool(
            re.search(r"破坏性(?:变更|更新|改动|变化|修改|调整|升级)", full)
        )
        if re.search(r"(^|\s)(fix|fixes|fixed|bug|bugfix)(\s|:|$)", low) or "修复" in desc or "修正" in desc:
            typ = "fix"
        elif re.search(r"(^|\s)(feat|feature|add|added|support)(\s|:|$)", low) or any(k in desc for k in ("新增", "增加", "支持")):
            typ = "feat"
        else:
            typ = "other"
    if breaking:
        return "breaking", desc
    if typ == "feat":
        return "feat", desc
    if typ == "fix":
        return "fix", desc
    return "other", desc


def extract_details(body):
    details = []
    for raw in body.splitlines():
        line = raw.strip()
        if not line:
            continue
        low = line.lower()
        if low.startswith(("co-authored-by:", "signed-off-by:", "reviewed-by:")):
            continue
        if line.startswith(("- ", "* ")):
            line = line[2:].strip()
        else:
            line = re.sub(r"^\d+\.\s+", "", line)
        if line:
            details.append(line)
    return details


def collect_commits(range_spec):
    raw = git("log", "--no-merges", "--pretty=format:%H%x1f%s%x1f%b%x1e", range_spec)
    commits = []
    for chunk in raw.split("\x1e"):
        chunk = chunk.strip("\n")
        if not chunk:
            continue
        parts = chunk.split("\x1f")
        if len(parts) < 2:
            continue
        sha = parts[0].strip()
        subject = parts[1].strip()
        body = parts[2] if len(parts) > 2 else ""
        if not subject:
            continue
        # 发布流程自己产生的版本提交不进 Release Notes
        if "[skip ci]" in subject.lower() or subject.lower().startswith("chore(release)"):
            continue
        category, desc = classify(subject, body)
        commits.append((category, desc, sha[:7], extract_details(body)))
    return commits


def bump(base, commits):
    x, y, z = map(int, base.split("."))
    if any(c[0] == "breaking" for c in commits):
        return f"{x + 1}.0.0"
    if any(c[0] == "feat" for c in commits):
        return f"{x}.{y + 1}.0"
    return f"{x}.{y}.{z + 1}"


def build_notes(commits):
    sections = [
        ("breaking", "破坏性变更"),
        ("feat", "新增与更新"),
        ("fix", "修复内容"),
        ("other", "其他更新"),
    ]
    lines = []
    for key, title in sections:
        items = []
        for cat, desc, sha, details in commits:
            if cat != key:
                continue
            items.append(f"- {desc} ({sha})")
            items.extend(f"  - {detail}" for detail in details)
        if not items:
            continue
        lines.append(f"## {title}")
        lines.extend(items)
        lines.append("")
    return "\n".join(lines).strip() + ("\n" if lines else "")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--output-dir", default="dist/release")
    parser.add_argument("--write-version", action="store_true")
    args = parser.parse_args()

    output_dir = Path(args.output_dir)
    output_dir.mkdir(parents=True, exist_ok=True)

    latest = latest_release_tag()
    range_spec = f"{latest}..HEAD" if latest else "HEAD"
    commits = collect_commits(range_spec)

    releasable = any(c[0] in RELEASE_CATEGORIES for c in commits)
    skip = not commits or not releasable
    if skip:
        version = latest[1:] if latest else base_version_from_go()
        notes = ""
        if commits and not releasable:
            print("skip_reason=仅 docs/chore 等非 feat/fix 提交，不递增版本、不发版")
    else:
        if latest:
            next_version = bump(latest[1:], commits)
        else:
            # 首次发布使用 internal/app/version.go 中的基准版本，不额外递增
            next_version = base_version_from_go()
        version = next_version
        notes = build_notes(commits)
        if args.write_version:
            p = Path("internal/app/version.go")
            text = p.read_text(encoding="utf-8")
            new_text = VERSION_GO_RE.sub(f'var version = "{version}"', text, count=1)
            p.write_text(new_text, encoding="utf-8")

    (output_dir / "notes.md").write_text(notes, encoding="utf-8")
    (output_dir / "version.txt").write_text(version + "\n", encoding="utf-8")
    print(f"version={version}")
    print(f"tag=v{version}")
    print(f"skip={'true' if skip else 'false'}")
    print("----- release notes -----")
    print(notes, end="")

    github_output = os.environ.get("GITHUB_OUTPUT")
    if github_output:
        with open(github_output, "a", encoding="utf-8") as fh:
            fh.write(f"version={version}\n")
            fh.write(f"tag=v{version}\n")
            fh.write(f"skip={'true' if skip else 'false'}\n")


if __name__ == "__main__":
    sys.exit(main())
