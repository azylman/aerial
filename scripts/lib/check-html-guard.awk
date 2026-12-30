function count_newlines(s,    n, p) {
    n = 0
    while ((p = index(s, "\n")) > 0) {
        n++
        s = substr(s, p + 1)
    }
    return n
}

{
    raw = raw $0 "\n"
}

END {
    # Pass 1: strip <!-- ... --> HTML comments while preserving newlines for exact line numbers.
    len = length(raw)
    clean = ""
    i = 1
    in_comment = 0
    while (i <= len) {
        if (in_comment) {
            if (substr(raw, i, 3) == "-->") {
                in_comment = 0
                clean = clean " "
                i += 3
                continue
            }
            if (substr(raw, i, 1) == "\n") clean = clean "\n"
            i++
            continue
        }
        if (substr(raw, i, 4) == "<!--") {
            in_comment = 1
            i += 4
            continue
        }
        clean = clean substr(raw, i, 1)
        i++
    }

    # Pass 2: inspect every <link ...> tag for fonts.googleapis.com.
    errors = 0
    cur_line = 1
    clen = length(clean)
    i = 1
    while (i <= clen) {
        c = substr(clean, i, 1)
        if (c == "<" && tolower(substr(clean, i, 5)) == "<link") {
            after = (i + 5 <= clen) ? substr(clean, i + 5, 1) : ""
            if (after ~ /^[ \t\r\n\/>]$/) {
                tag_start_line = cur_line
                tag = ""
                quote = ""
                while (i <= clen) {
                    tc = substr(clean, i, 1)
                    tag = tag tc
                    if (tc == "\n") cur_line++
                    if (quote != "") {
                        if (tc == quote) quote = ""
                    } else if (tc == "\"" || tc == "\047") {
                        quote = tc
                    } else if (tc == ">") {
                        break
                    }
                    i++
                }
                low_tag = tolower(tag)
                if (match(low_tag, /fonts\.googleapis\.com/)) {
                    hit_line = tag_start_line + count_newlines(substr(low_tag, 1, RSTART - 1))
                    printf "🚨 [Aerial Verify] %s:%d: external fonts.googleapis.com <link> is forbidden (use self-hosted Geist and Geist Mono from @aerial/ui)\n", file, hit_line > "/dev/stderr"
                    errors++
                }
                i++
                continue
            }
        }
        if (c == "\n") cur_line++
        i++
    }
    exit (errors > 0 ? 1 : 0)
}
