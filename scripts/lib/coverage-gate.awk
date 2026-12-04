BEGIN {
    split(filter, fa, " ")
    for (i in fa) {
        k = fa[i]
        sub(/^github\.com\/azylman\/aerial\/?/, "", k)
        sub(/^\.\/?/, "", k)
        sub(/\/$/, "", k)
        if (k != "") want[k] = 1
    }
}
function normalize(p) {
    sub(/^github\.com\/azylman\/aerial\/?/, "", p)
    sub(/^\.\/?/, "", p)
    return p
}
function package_of(f,   n, parts) {
    n = split(f, parts, "/")
    if (n <= 1) return f
    return substr(f, 1, length(f) - length(parts[n]) - 1)
}
/^SF:/ {
    cur = normalize(substr($0, 4))
    cur_go = (cur ~ /\.go$/)
    cur_skip = (cur ~ /^images\/cmd\/testsample(\/|$)/)
    next
}
/^DA:/ {
    if (!cur_go || cur_skip) next
    rest = substr($0, 4)
    split(rest, da, ",")
    line = da[1] + 0
    hits = da[2] + 0
    key = cur SUBSEP line
    if (!(key in hit)) {
        hit[key] = (hits > 0) ? 1 : 0
        kp = package_of(cur)
        pkg_of_key[key] = kp
    } else if (hits > 0) {
        hit[key] = 1
    }
    seen_go = 1
    next
}
/^end_of_record/ {
    cur = ""
    cur_go = 0
    cur_skip = 0
    next
}
END {
    if (!seen_go) {
        printf "🚨 [Aerial Verify] No .go coverage records parsed from LCOV report.\n" > "/dev/stderr"
        exit 1
    }
    for (key in hit) {
        p = pkg_of_key[key]
        p_tot[p] += 1
        if (hit[key]) p_cov[p] += 1
    }
    fail = 0
    for (p in p_tot) {
        if (mode != "full" && !(p in want)) continue
        if (p_tot[p] > 0 && p_cov[p] * 1000 < 930 * p_tot[p]) {
            printf "🚨 [Aerial Verify] %s: %.1f%% below 93.0%% floor\n", p, (p_cov[p]/p_tot[p])*100.0 > "/dev/stderr"
            fail = 1
        }
    }
    if (fail) exit 1
}
