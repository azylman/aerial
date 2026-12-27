#!/usr/bin/env bash
set -euo pipefail

SCRIPT="$(pwd)/scripts/affected-oci-images.sh"
[ -x "$SCRIPT" ] || SCRIPT="$(dirname "${BASH_SOURCE[0]}")/affected-oci-images.sh"
TMP="$(mktemp -d "${TEST_TMPDIR:-/tmp}/affected-oci-test.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT

assert_eq() {
  [ "$1" = "$2" ] || { echo "FAIL ($3): expected='$1' actual='$2'" >&2; exit 1; }
}

setup_repo() {
  mkdir -p "$1/services/eri" "$1/images"
  git -C "$1" init -q
  git -C "$1" config user.email "t@e.com"
  git -C "$1" config user.name "T"
  printf '# r\n' > "$1/BUILD.bazel"
  printf '# e\n' > "$1/services/eri/BUILD.bazel"
  printf 'package main\n' > "$1/services/eri/main.go"
  printf '# i\n' > "$1/images/BUILD.bazel"
  git -C "$1" add . && git -C "$1" commit -q -m "init"
}

mk_stub() { printf '#!/usr/bin/env bash\n%s\n' "$2" > "$1"; chmod +x "$1"; }

# 1: Normal rdeps without target-determinator
R1="$TMP/r1" B1="$TMP/b1"; mkdir -p "$B1"; setup_repo "$R1"; BASE1=$(git -C "$R1" rev-parse HEAD)
printf '// c\n' >> "$R1/services/eri/main.go"; git -C "$R1" commit -qam "eri"
mk_stub "$B1/bazel" '[[ "$2" == *"rdeps(//images:all,"* ]] && echo "//images:eri" || exit 1'
mk_stub "$B1/target-determinator" 'echo "unexpected td" >&2; exit 99'
OUT1=$(cd "$R1" && PATH="$B1:$PATH" "$SCRIPT" --base "$BASE1" --mode-file "$TMP/m1")
assert_eq "//images:eri" "$OUT1" "rdeps output"; assert_eq "rdeps" "$(cat "$TMP/m1")" "rdeps mode"
# 2: Wiring file with target-determinator
R2="$TMP/r2" B2="$TMP/b2"; mkdir -p "$B2"; setup_repo "$R2"; BASE2=$(git -C "$R2" rev-parse HEAD)
printf '# u\n' >> "$R2/images/BUILD.bazel"; git -C "$R2" commit -qam "wiring"
mk_stub "$B2/bazel" 'echo "unexpected bazel" >&2; exit 99'
mk_stub "$B2/target-determinator" "[ \"\$4\" = \"$BASE2\" ] && printf '//images:haro\n//images:eri\n//images:eri\n//other:x\n' || exit 1"
OUT2=$(cd "$R2" && PATH="$B2:$PATH" "$SCRIPT" --base "$BASE2" --mode-file "$TMP/m2")
assert_eq "$(printf '//images:eri\n//images:haro')" "$OUT2" "td output"; assert_eq "target-determinator" "$(cat "$TMP/m2")" "td mode"
# 3: Wiring file fallback when target-determinator absent
B3="$TMP/b3"; mkdir -p "$B3"
mk_stub "$B3/bazel" '[ "$2" = "kind(\"oci_image\", //images:all) - filter(\"_image\$\", //images:all)" ] && printf "//images:eri\n//images:eri_image\n//images:haro\n" || exit 1'
OUT3=$(cd "$R2" && PATH="$B3:/usr/bin:/bin" "$SCRIPT" --base "$BASE2" --mode-file "$TMP/m3")
assert_eq "$(printf '//images:eri\n//images:haro')" "$OUT3" "absent td fallback"; assert_eq "full" "$(cat "$TMP/m3")" "absent td mode"
# 4: Wiring file fallback when target-determinator fails
B4="$TMP/b4"; mkdir -p "$B4"; cp "$B3/bazel" "$B4/bazel"; mk_stub "$B4/target-determinator" 'exit 1'
OUT4=$(cd "$R2" && PATH="$B4:$PATH" "$SCRIPT" --base "$BASE2" --mode-file "$TMP/m4")
assert_eq "$(printf '//images:eri\n//images:haro')" "$OUT4" "failed td fallback"; assert_eq "full" "$(cat "$TMP/m4")" "failed td mode"
# 5: --force-all (stub answers rdeps differently so ignoring --force-all fails)
B5="$TMP/b5"; mkdir -p "$B5"
mk_stub "$B5/bazel" 'if [[ "$2" == *"rdeps(//images:all,"* ]]; then echo "//images:eri"; elif [ "$2" = "kind(\"oci_image\", //images:all) - filter(\"_image\$\", //images:all)" ]; then printf "//images:eri\n//images:eri_image\n//images:haro\n"; else exit 1; fi'
OUT5=$(cd "$R1" && PATH="$B5:$PATH" "$SCRIPT" --base "$BASE1" --force-all --mode-file "$TMP/m5")
assert_eq "$(printf '//images:eri\n//images:haro')" "$OUT5" "force-all output"; assert_eq "full" "$(cat "$TMP/m5")" "force-all mode"
# 6: --single-arch rdeps keeps _image targets and queries ^oci_image rule$
B6="$TMP/b6"; mkdir -p "$B6"
mk_stub "$B6/bazel" 'if [[ "$2" == "kind(\"^oci_image rule\$\", rdeps(//images:all,"* ]]; then printf "//images:eri_image\n//images:single_only\n//other:x\n"; else exit 1; fi'
mk_stub "$B6/target-determinator" 'echo "unexpected td" >&2; exit 99'
OUT6=$(cd "$R1" && PATH="$B6:$PATH" "$SCRIPT" --single-arch --base "$BASE1" --mode-file "$TMP/m6")
assert_eq "$(printf '//images:eri_image\n//images:single_only')" "$OUT6" "single-arch rdeps output"; assert_eq "rdeps" "$(cat "$TMP/m6")" "single-arch rdeps mode"
# 7: --single-arch target-determinator queries ^oci_image rule$ and keeps _image targets
B7="$TMP/b7"; mkdir -p "$B7"; mk_stub "$B7/bazel" 'echo "unexpected bazel" >&2; exit 99'
mk_stub "$B7/target-determinator" "[ \"\$1\" = '--targets=kind(\"^oci_image rule\$\", //images:all)' ] && [ \"\$4\" = \"$BASE2\" ] && printf '//images:haro_image\n//images:eri_image\n//images:single_only\n//other:x\n' || exit 1"
OUT7=$(cd "$R2" && PATH="$B7:$PATH" "$SCRIPT" --single-arch --base "$BASE2" --mode-file "$TMP/m7")
assert_eq "$(printf '//images:eri_image\n//images:haro_image\n//images:single_only')" "$OUT7" "single-arch td output"; assert_eq "target-determinator" "$(cat "$TMP/m7")" "single-arch td mode"
# 8: --single-arch full fallback queries ^oci_image rule$ and keeps _image targets
B8="$TMP/b8"; mkdir -p "$B8"
mk_stub "$B8/bazel" '[ "$2" = "kind(\"^oci_image rule\$\", //images:all)" ] && printf "//images:eri_image\n//images:single_only\n//images:haro_image\n" || exit 1'
OUT8=$(cd "$R2" && PATH="$B8:/usr/bin:/bin" "$SCRIPT" --single-arch --base "$BASE2" --mode-file "$TMP/m8")
assert_eq "$(printf '//images:eri_image\n//images:haro_image\n//images:single_only')" "$OUT8" "single-arch full fallback output"; assert_eq "full" "$(cat "$TMP/m8")" "single-arch full fallback mode"
# 9: .bazelversion change skips target-determinator and emits full mode directly
# (stub succeeds with distinct output so removing the skip fails both assertions)
R9="$TMP/r9" B9="$TMP/b9"; mkdir -p "$B9"; setup_repo "$R9"; BASE9=$(git -C "$R9" rev-parse HEAD)
printf '9.4.0\n' > "$R9/.bazelversion"; git -C "$R9" add .bazelversion && git -C "$R9" commit -qm "bazel bump"
mk_stub "$B9/bazel" '[ "$2" = "kind(\"^oci_image rule\$\", //images:all)" ] && printf "//images:eri_image\n//images:haro_image\n" || exit 1'
mk_stub "$B9/target-determinator" 'printf "//images:td_only\n"'
OUT9=$(cd "$R9" && PATH="$B9:$PATH" "$SCRIPT" --single-arch --base "$BASE9" --mode-file "$TMP/m9")
assert_eq "$(printf '//images:eri_image\n//images:haro_image')" "$OUT9" "bazelversion full output"; assert_eq "full" "$(cat "$TMP/m9")" "bazelversion full mode"
# 10: root pnpm-lock.yaml and pnpm-workspace.yaml changes route through global wiring (target-determinator)
R10="$TMP/r10" B10="$TMP/b10"; mkdir -p "$B10"; setup_repo "$R10"
printf 'lockfileVersion: 9.0\n' > "$R10/pnpm-lock.yaml"
printf 'packages:\n  - web/ui\n' > "$R10/pnpm-workspace.yaml"
git -C "$R10" add pnpm-lock.yaml pnpm-workspace.yaml && git -C "$R10" commit -qm "add workspace"
BASE10=$(git -C "$R10" rev-parse HEAD)
printf '# dep bump\n' >> "$R10/pnpm-lock.yaml"; git -C "$R10" commit -qam "pnpm-lock bump"
mk_stub "$B10/bazel" 'echo "unexpected bazel" >&2; exit 99'
mk_stub "$B10/target-determinator" "[ \"\$4\" = \"$BASE10\" ] && printf '//images:console\n//images:setup-wizard\n' || exit 1"
OUT10=$(cd "$R10" && PATH="$B10:$PATH" "$SCRIPT" --base "$BASE10" --mode-file "$TMP/m10")
assert_eq "$(printf '//images:console\n//images:setup-wizard')" "$OUT10" "pnpm-lock td output"; assert_eq "target-determinator" "$(cat "$TMP/m10")" "pnpm-lock td mode"
BASE10B=$(git -C "$R10" rev-parse HEAD)
printf '  - web/site\n' >> "$R10/pnpm-workspace.yaml"; git -C "$R10" commit -qam "pnpm-workspace bump"
mk_stub "$B10/target-determinator" "[ \"\$4\" = \"$BASE10B\" ] && printf '//images:console\n//images:setup-wizard\n' || exit 1"
OUT10B=$(cd "$R10" && PATH="$B10:$PATH" "$SCRIPT" --base "$BASE10B" --mode-file "$TMP/m10b")
assert_eq "$(printf '//images:console\n//images:setup-wizard')" "$OUT10B" "pnpm-workspace td output"; assert_eq "target-determinator" "$(cat "$TMP/m10b")" "pnpm-workspace td mode"

echo "PASS"
