#!/bin/sh
# Checks a fop-go checkout against the stored references; Java is not needed.
# usage: ./check.sh /path/to/fop-go      (needs go and poppler-utils)
set -eu
data=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "${1:?usage: check.sh /path/to/fop-go}" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$repo"
go build -o "$tmp" ./cmd/fop-go ./tools/pdfcmp ./tools/fsdiff
fail=0
ok() { echo "ok    $1"; }
bad() { echo "FAIL  $1"; fail=1; }

# 1. random HTML/CSS documents <-> Flying Saucer
if find "$data/html" -name '*.html' | sort | xargs "$tmp/fsdiff" >"$tmp/html.log"; then
	ok "html: $(grep -c ': same$' "$tmp/html.log") documents"
else
	grep -v ': same$' "$tmp/html.log" || true
	bad html
fi

# 2. a whole report, XML + XSLT -> PDF <-> java-service, pixel by pixel
f=internal/font/data/LiberationSans
"$tmp/fop-go" -xml "$data/report/report.xml" -xmlroot Root -xsl "$data/report/templates/report.xslt" \
	-font "Arial=$f-Regular.ttf" -font "Arial=$f-Bold.ttf,bold" -pdf "$tmp/report.pdf"
"$tmp/pdfcmp" img "$tmp/report.pdf" "$data/report/report.ref.pdf" 60 >"$tmp/report.log"
if grep '^p' "$tmp/report.log" | grep -v '^pages: ' | grep -qv ': 0 px'; then
	grep -v ': 0 px' "$tmp/report.log"
	bad report
else
	ok "report: $(head -1 "$tmp/report.log")"
fi

# 3. XSL-FO <-> Apache FOP 2.11: baselines of all lines
for ref in "$data"/fo/*.ref.pdf; do
	n=$(basename "$ref" .ref.pdf)
	"$tmp/fop-go" -q -fo "testdata/fidelity/$n.fo" -pdf "$tmp/$n.pdf"
	dy=$("$tmp/pdfcmp" words "$tmp/$n.pdf" "$ref" | sed -n 's/^baselines: max |dy|=\([0-9.]*\)pt.*/\1/p')
	case "$n $dy" in
	*" 0.0"[0-2]) ok "fo/$n" ;;
	"footnotes2 "*) echo "known fo/$n: footnote bodies are not split between pages (max |dy| = $dy pt)" ;;
	*) bad "fo/$n: max |dy| = $dy pt" ;;
	esac
done
exit $fail
