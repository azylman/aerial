#!/usr/bin/env bash
# Sourced helper: narrow go.mod / MODULE.bazel changes to scoped rdeps when safe, failing closed to full mode.

_gomod_strip_go_deps_use_repo() {
    awk '
        in_gd { if (/\)/) in_gd = 0; next }
        /^[[:space:]]*use_repo\([[:space:]]*go_deps[[:space:]]*,/ { if (!/\)/) in_gd = 1; next }
        /^[[:space:]]*use_repo\([[:space:]]*$/ { buf = $0; pending = 1; next }
        pending {
            pending = 0
            if ($0 ~ /^[[:space:]]*go_deps[[:space:]]*,/) { if (!/\)/) in_gd = 1; next }
            print buf
        }
        { print }
        END { if (pending) print buf }
    '
}

_gomod_extract_go_deps_repos() {
    awk '
        /^[[:space:]]*use_repo\([[:space:]]*go_deps[[:space:]]*,/ { in_gd = 1 }
        /^[[:space:]]*use_repo\([[:space:]]*$/ { pending = 1; next }
        pending { pending = 0; if ($0 ~ /^[[:space:]]*go_deps[[:space:]]*,/) in_gd = 1 }
        in_gd {
            line = $0
            while (match(line, /"[^"]+"/)) {
                print substr(line, RSTART + 1, RLENGTH - 2)
                line = substr(line, RSTART + RLENGTH)
            }
            if (/\)/) in_gd = 0
        }
    ' "$1"
}

_gomod_path_to_bazel_repo() {
    local mod="$1" domain rest rev="" seg i
    domain="${mod%%/*}"
    if [ "$domain" = "$mod" ]; then rest=""; else rest="${mod#*/}"; fi
    IFS='.' read -r -a segs <<< "$domain"
    for ((i = ${#segs[@]} - 1; i >= 0; i--)); do seg="${segs[$i]}"; rev="${rev:+${rev}_}${seg}"; done
    printf '%s\n' "${rev}${rest:+_${rest}}" | tr '[:upper:]' '[:lower:]' | sed -E 's/[^a-z0-9]+/_/g; s/^_+//; s/_+$//'
}

resolve_gomod_scope() {
    local mode="$1" base_ref="$2" changed_files="$3"
    GOMOD_FORCE_FULL=0; GOMOD_BAZEL_PKGS=()
    local has_gomod=0 has_module=0
    echo "$changed_files" | grep -q -E '^go\.mod$' && has_gomod=1
    echo "$changed_files" | grep -q -E '^MODULE\.bazel$' && has_module=1
    [ "$has_gomod" -eq 0 ] && [ "$has_module" -eq 0 ] && return 0

    if [ "$has_module" -eq 1 ]; then
        local old_ref new_ref old_mod new_mod
        if [ "$mode" = "staged" ]; then old_ref="HEAD:MODULE.bazel"; new_ref=":MODULE.bazel"
        else old_ref="${base_ref}:MODULE.bazel"; new_ref="HEAD:MODULE.bazel"; fi
        old_mod=$(git show "$old_ref" 2>/dev/null | _gomod_strip_go_deps_use_repo) || { GOMOD_FORCE_FULL=1; return 0; }
        new_mod=$(git show "$new_ref" 2>/dev/null | _gomod_strip_go_deps_use_repo) || { GOMOD_FORCE_FULL=1; return 0; }
        [ "$old_mod" != "$new_mod" ] && { GOMOD_FORCE_FULL=1; return 0; }
    fi
    [ "$has_gomod" -eq 0 ] && return 0

    local diff_out old_gm new_gm
    if [ "$mode" = "staged" ]; then
        old_gm=$(git show HEAD:go.mod 2>/dev/null) && new_gm=$(git show :go.mod 2>/dev/null) && diff_out=$(git diff --cached -U0 -- go.mod 2>/dev/null) || { GOMOD_FORCE_FULL=1; return 0; }
    else
        old_gm=$(git show "${base_ref}:go.mod" 2>/dev/null) && new_gm=$(git show HEAD:go.mod 2>/dev/null) && diff_out=$(git diff -U0 "${base_ref}...HEAD" -- go.mod 2>/dev/null) || { GOMOD_FORCE_FULL=1; return 0; }
    fi
    printf '%s\n%s\n' "$old_gm" "$new_gm" | grep -q -E '^[[:space:]]*(replace|exclude|retract)([[:space:]]|\(|$)' && { GOMOD_FORCE_FULL=1; return 0; }

    local removed_mods=() line prefix body mod ver
    while IFS= read -r line; do
        case "$line" in '+++'*|'---'*|'@@'*|'diff '*|'index '*) continue ;; '+'*|'-'*) ;; *) continue ;; esac
        prefix="${line:0:1}"; body="${line:1}"
        body="${body#"${body%%[![:space:]]*}"}"; body="${body%%//*}"; body="${body%"${body##*[![:space:]]}"}"
        [ -z "$body" ] && continue
        case "$body" in
            'require ('|')') continue ;;
            go\ *|toolchain\ *|replace*|exclude*|retract*|module\ *|*'=>'*) GOMOD_FORCE_FULL=1; return 0 ;;
        esac
        body="${body#require }"; body="${body#"${body%%[![:space:]]*}"}"
        read -r mod ver _ <<< "$body"
        if [ -z "$mod" ] || [ -z "$ver" ] || [[ "$ver" != v* ]]; then GOMOD_FORCE_FULL=1; return 0; fi
        [ "$prefix" = "-" ] && removed_mods+=("$mod")
    done <<< "$diff_out"
    [ ${#removed_mods[@]} -eq 0 ] && return 0

    [ -f "MODULE.bazel" ] || { GOMOD_FORCE_FULL=1; return 0; }
    local go_deps_repos repo
    go_deps_repos=$(_gomod_extract_go_deps_repos "MODULE.bazel")
    while IFS= read -r mod; do
        [ -z "$mod" ] && continue
        repo=$(_gomod_path_to_bazel_repo "$mod")
        if printf '%s\n' "$go_deps_repos" | grep -qxF "$repo"; then GOMOD_BAZEL_PKGS+=("@${repo}//...")
        else GOMOD_FORCE_FULL=1; GOMOD_BAZEL_PKGS=(); return 0; fi
    done < <(printf '%s\n' "${removed_mods[@]}" | sort -u)
}
