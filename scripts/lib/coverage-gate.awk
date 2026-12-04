# coverage-gate.awk — combined LCOV coverage gate.
#
# Reads a Bazel --combined_report=lcov report (SF/DA/LF/LH records) from each
# file operand, counts only Go sources, excludes the synthetic
# images/cmd/testsample calibration binary, and enforces a calibrated floor
# both repo-wide (combined totals) and per package (SF directory).
#
# Usage: awk -f scripts/lib/coverage-gate.awk <combined-report.dat>
#        awk -v floor=90.0 -f scripts/lib/coverage-gate.awk <report.dat>
#
# Hermetic unit test: scripts/lib/coverage-gate_test.sh

function is_wanted(path) {
    if (path !~ /\.go$/) return 0
    if (index(path, "images/cmd/testsample") > 0) return 0
    return 1
}

function pkg_of(path,   p) {
    p = path
    sub(/\/[^\/]*$/, "", p)
    if (p == "") p = path
    return p
}

function flush(   found, hit, p) {
    if (current == "") return
    if (wanted) {
        if (have_summary) {
            found = sum_found
            hit = sum_hit
        } else {
            found = da_found
            hit = da_hit
        }
        total_found += found
        total_hit += hit
        p = pkg_of(current)
        pkg_found[p] += found
        pkg_hit[p] += hit
    }
    current = ""
    wanted = 0
}

BEGIN {
    if (floor == "") floor = 93.0
    floor += 0
    current = ""
    total_found = 0
    total_hit = 0
}

/^SF:/ {
    flush()
    current = substr($0, 4)
    wanted = is_wanted(current)
    da_found = 0
    da_hit = 0
    sum_found = 0
    sum_hit = 0
    have_summary = 0
    next
}

/^DA:/ {
    if (wanted && current != "") {
        n = split(substr($0, 4), parts, ",")
        if (n >= 2) {
            da_found++
            if ((parts[2] + 0) > 0) da_hit++
        }
    }
    next
}

/^LF:/ {
    if (current != "") {
        sum_found = substr($0, 4) + 0
        have_summary = 1
    }
    next
}

/^LH:/ {
    if (current != "") sum_hit = substr($0, 4) + 0
    next
}

/^end_of_record/ {
    flush()
    next
}

END {
    flush()
    if (total_found == 0) {
        print "coverage gate: no Go records in combined LCOV report" > "/dev/stderr"
        exit 1
    }
    fail = 0
    for (p in pkg_found) {
        if (pkg_found[p] > 0) {
            ppct = (pkg_hit[p] / pkg_found[p]) * 100.0
            if (ppct < floor) {
                printf "coverage gate FAIL: package %s %.1f%% (%d/%d lines) below %.1f%% floor\n", p, ppct, pkg_hit[p], pkg_found[p], floor > "/dev/stderr"
                fail = 1
            }
        }
    }
    pct = (total_hit / total_found) * 100.0
    if (pct < floor) {
        printf "coverage gate FAIL: %.1f%% (%d/%d lines) below %.1f%% floor\n", pct, total_hit, total_found, floor > "/dev/stderr"
        exit 1
    }
    if (fail) exit 1
    printf "coverage gate PASS: %.1f%% (%d/%d lines) >= %.1f%% floor\n", pct, total_hit, total_found, floor
}
