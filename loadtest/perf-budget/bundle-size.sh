#!/bin/bash
# The performance budget's front-end half ( .github/workflows/perf-budget.yml ):
# what a visitor downloads, gzipped, main's build against the PR's.
#   bundle-size.sh MAIN_DIST PR_DIST
# Prints a Markdown table; exits 1 when the PR adds over 10% and over 2 KB
# to the JavaScript, the CSS or the page.
set -euo pipefail
python3 - "$1" "$2" <<'PY'
import glob, gzip, os, sys
def size(dist, pattern):
    return sum(len(gzip.compress(open(f, "rb").read(), 9)) for f in glob.glob(os.path.join(dist, pattern), recursive=True))
over = False
print("| what ( gzipped ) | main | PR | change | budget |")
print("|---|---|---|---|---|")
for name, pat in (("JavaScript", "assets/**/*.js"), ("CSS", "assets/**/*.css"), ("index.html", "index.html")):
    m, q = size(sys.argv[1], pat), size(sys.argv[2], pat)
    if m == 0 and q == 0:
        continue
    bad = q > m * 1.10 and q - m > 2048
    over |= bad
    ch = f"{(q - m) / m * 100:+.1f}%" if m else "new"
    print(f"| {name} | {m / 1024:.1f} KB | {q / 1024:.1f} KB | {ch} | {'**over**' if bad else 'ok'} |")
sys.exit(1 if over else 0)
PY
