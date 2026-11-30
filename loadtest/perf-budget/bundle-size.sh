#!/bin/bash
# The performance budget's front-end half ( .github/workflows/perf-budget.yml ):
# what a visitor downloads, gzipped, main's build against the PR's.
#   bundle-size.sh MAIN_DIST PR_DIST
# JavaScript in two rows: what index.html loads ( it holds up the page )
# and what is fetched later ( import(), after load ). Prints a Markdown
# table; exits 1 when the PR adds over 10% and over 2 KB to any row.
set -euo pipefail
python3 - "$1" "$2" <<'PY'
import glob, gzip, os, re, sys

def gz(path):
    return len(gzip.compress(open(path, "rb").read(), 9))

def sizes(dist):
    html = open(os.path.join(dist, "index.html")).read()
    at_load = {os.path.basename(m) for m in re.findall(r'(?:src|href)="[^"]*/(assets/[^"]+\.js)"', html)}
    out = {"js-load": 0, "js-later": 0, "css": 0, "html": gz(os.path.join(dist, "index.html"))}
    for f in glob.glob(os.path.join(dist, "assets", "**", "*"), recursive=True):
        name = os.path.basename(f)
        if f.endswith(".js"):
            out["js-load" if name in at_load else "js-later"] += gz(f)
        elif f.endswith(".css"):
            out["css"] += gz(f)
    return out

m, q = sizes(sys.argv[1]), sizes(sys.argv[2])
over = False
print("| what ( gzipped ) | main | PR | change | budget |")
print("|---|---|---|---|---|")
for key, name in (("js-load", "JavaScript at load"), ("js-later", "JavaScript fetched later"),
                  ("css", "CSS"), ("html", "index.html")):
    a, b = m[key], q[key]
    if a == 0 and b == 0:
        continue
    bad = b > a * 1.10 and b - a > 2048
    over |= bad
    ch = f"{(b - a) / a * 100:+.1f}%" if a else "new"
    print(f"| {name} | {a / 1024:.1f} KB | {b / 1024:.1f} KB | {ch} | {'**over**' if bad else 'ok'} |")
sys.exit(1 if over else 0)
PY
