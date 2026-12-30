function count_newlines(s,    n, p) {
    n = 0
    while ((p = index(s, "\n")) > 0) {
        n++
        s = substr(s, p + 1)
    }
    return n
}

function read_tag(start_idx, start_line,    t, q, j, tc) {
    t = ""
    q = ""
    cur_line = start_line
    for (j = start_idx; j <= clen; j++) {
        tc = substr(clean, j, 1)
        t = t tc
        if (tc == "\n") cur_line++
        if (q != "") {
            if (tc == q) q = ""
        } else if (tc == "\"" || tc == "\047") {
            q = tc
        } else if (tc == ">") {
            break
        }
    }
    tag_end_idx = j
    return t
}

# Extracts the value and line offset (0-based within tag) of an HTML attribute.
# Sets attr_found=1, attr_val, attr_line_off.
function get_attr(tag, wanted,    tlen, p, ch, name, vstart, q, v, nstart) {
    attr_found = 0
    attr_val = ""
    attr_line_off = 0
    wanted = tolower(wanted)
    tlen = length(tag)
    p = 1
    # Skip opening '<tagname'
    while (p <= tlen && substr(tag, p, 1) !~ /^[ \t\r\n\/>]$/) p++
    while (p <= tlen) {
        ch = substr(tag, p, 1)
        if (ch ~ /^[ \t\r\n\/]$/) {
            p++
            continue
        }
        if (ch == ">") break
        nstart = p
        name = ""
        while (p <= tlen && substr(tag, p, 1) !~ /^[ \t\r\n=\/>]$/) {
            name = name substr(tag, p, 1)
            p++
        }
        if (name == "") {
            p++
            continue
        }
        while (p <= tlen && substr(tag, p, 1) ~ /^[ \t\r\n]$/) p++
        v = ""
        vstart = p
        if (p <= tlen && substr(tag, p, 1) == "=") {
            p++
            while (p <= tlen && substr(tag, p, 1) ~ /^[ \t\r\n]$/) p++
            vstart = p
            if (p <= tlen && (substr(tag, p, 1) == "\"" || substr(tag, p, 1) == "\047")) {
                q = substr(tag, p, 1)
                p++
                vstart = p
                while (p <= tlen && substr(tag, p, 1) != q) {
                    v = v substr(tag, p, 1)
                    p++
                }
                if (p <= tlen) p++
            } else {
                while (p <= tlen && substr(tag, p, 1) !~ /^[ \t\r\n>]$/) {
                    v = v substr(tag, p, 1)
                    p++
                }
            }
        }
        if (tolower(name) == wanted) {
            attr_found = 1
            attr_val = v
            attr_line_off = count_newlines(substr(tag, 1, vstart - 1))
            return
        }
    }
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

    # Pass 2: inspect <link>, <meta>, and <body> tags.
    errors = 0
    cur_line = 1
    clen = length(clean)
    i = 1
    while (i <= clen) {
        c = substr(clean, i, 1)
        if (c == "<") {
            low5 = tolower(substr(clean, i, 5))
            if (low5 == "<link" || low5 == "<meta" || low5 == "<body") {
                after = (i + 5 <= clen) ? substr(clean, i + 5, 1) : ""
                if (after ~ /^[ \t\r\n\/>]$/) {
                    tag_start_line = cur_line
                    tag = read_tag(i, cur_line)
                    low_tag = tolower(tag)
                    if (low5 == "<link") {
                        if (match(low_tag, /fonts\.googleapis\.com/)) {
                            hit_line = tag_start_line + count_newlines(substr(low_tag, 1, RSTART - 1))
                            printf "🚨 [Aerial Verify] %s:%d: external fonts.googleapis.com <link> is forbidden (use self-hosted Geist and Geist Mono from @aerial/ui)\n", file, hit_line > "/dev/stderr"
                            errors++
                        }
                        if (match(low_tag, /fonts\.gstatic\.com/)) {
                            hit_line = tag_start_line + count_newlines(substr(low_tag, 1, RSTART - 1))
                            printf "🚨 [Aerial Verify] %s:%d: external fonts.gstatic.com <link> is forbidden (use self-hosted Geist and Geist Mono from @aerial/ui)\n", file, hit_line > "/dev/stderr"
                            errors++
                        }
                    } else if (low5 == "<meta") {
                        get_attr(tag, "name")
                        meta_name = tolower(attr_val)
                        gsub(/^[ \t\r\n]+|[ \t\r\n]+$/, "", meta_name)
                        if (attr_found && meta_name == "theme-color") {
                            get_attr(tag, "content")
                            if (!attr_found) {
                                printf "🚨 [Aerial Verify] %s:%d: theme-color <meta> is missing content attribute (must be #171324 for dark or #ebe5da for light)\n", file, tag_start_line > "/dev/stderr"
                                errors++
                            } else {
                                meta_content = attr_val
                                meta_line_off = attr_line_off
                                norm_content = tolower(meta_content)
                                gsub(/^[ \t\r\n]+|[ \t\r\n]+$/, "", norm_content)
                                if (norm_content != "#171324" && norm_content != "#ebe5da") {
                                    hit_line = tag_start_line + meta_line_off
                                    printf "🚨 [Aerial Verify] %s:%d: invalid theme-color \"%s\" is forbidden (must be #171324 for dark or #ebe5da for light)\n", file, hit_line, meta_content > "/dev/stderr"
                                    errors++
                                }
                            }
                        }
                    } else if (low5 == "<body") {
                        get_attr(tag, "class")
                        if (attr_found) {
                            body_cls = attr_val
                            body_line_off = attr_line_off
                            ncls = split(body_cls, cls_arr, /[ \t\r\n]+/)
                            for (ci = 1; ci <= ncls; ci++) {
                                if (cls_arr[ci] == "ae-ambient-backdrop") {
                                    hit_line = tag_start_line + body_line_off
                                    printf "🚨 [Aerial Verify] %s:%d: redundant \"ae-ambient-backdrop\" class on <body> is forbidden (@aerial/ui/styles/theme.css applies it globally)\n", file, hit_line > "/dev/stderr"
                                    errors++
                                }
                            }
                        }
                    }
                    i = tag_end_idx + 1
                    continue
                }
            }
        }
        if (c == "\n") cur_line++
        i++
    }
    exit (errors > 0 ? 1 : 0)
}
