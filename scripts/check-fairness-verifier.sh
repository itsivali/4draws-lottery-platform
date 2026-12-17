#!/usr/bin/env bash
# The public verifier (github.com/itsivali/4draws-fairness, cmd/verifier) must check exactly what tools/verifier
# checks: anyone verifying a published draw uses the public one. This compares the verifier's code and golden
# fixtures, ignoring only the package comments and test paths that differ by repository.
set -euo pipefail
repo=${FAIRNESS_REPO:-https://github.com/itsivali/4draws-fairness.git}
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
git clone -q --depth 1 "$repo" "$dir"
fail=0
for f in draw.go physical.go; do
  if ! diff -u "tools/verifier/$f" "$dir/cmd/verifier/$f"; then
    echo "MISMATCH: cmd/verifier/$f differs from tools/verifier/$f" >&2
    fail=1
  fi
done
# tests: the same, once the fixture paths are the public repository's
for f in draw_test.go physical_test.go; do
  if ! diff -u <(sed -e 's|"\.\./\.\./internal/draws/testdata/|"testdata/|g' -e '/^\/\/ The golden certificate/d' "tools/verifier/$f") \
               <(sed -e '/^\/\/ The golden certificate/d' "$dir/cmd/verifier/$f"); then
    echo "MISMATCH: cmd/verifier/$f differs from tools/verifier/$f" >&2
    fail=1
  fi
done
for f in certificate.json entries.jsonl fallback_certificate.json fallback_manifest.txt; do
  if ! cmp -s "internal/draws/testdata/$f" "$dir/cmd/verifier/testdata/$f"; then
    echo "MISMATCH: golden fixture $f differs" >&2
    fail=1
  fi
done
(cd "$dir" && go test ./...) || fail=1
if [ "$fail" -ne 0 ]; then
  echo "The public verifier is out of date: update 4draws-fairness from tools/verifier (docs/release/acceptance-matrix.md, AT-29)." >&2
  exit 1
fi
echo "4draws-fairness verifier matches tools/verifier"
