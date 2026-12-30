function count_newlines(s,    n, p) {
    n = 0
    while ((p = index(s, "\n")) > 0) {
        n++
        s = substr(s, p + 1)
    }
    return n
}

function trim(s) {
    gsub(/^[ \t\r\n]+|[ \t\r\n]+$/, "", s)
    return s
}

function emit(line, msg) {
    printf "🚨 [Aerial Verify] %s:%d: %s\n", file, line, msg > "/dev/stderr"
    errors++
}

function is_reduced_motion_media(prelude,    norm, rest, n, i, q, parts) {
    norm = tolower(prelude)
    gsub(/[ \t\r\n]+/, " ", norm)
    norm = trim(norm)
    if (norm !~ /^@media([ (]|$)/) return 0
    rest = substr(norm, 7)
    n = split(rest, parts, ",")
    if (n == 0) return 0
    for (i = 1; i <= n; i++) {
        q = trim(parts[i])
        if (q == "") return 0
        if (q ~ /(^|[^a-z0-9_-])not([^a-z0-9_-]|$)/) return 0
        if (q !~ /prefers-reduced-motion[ \t]*:[ \t]*reduce/) return 0
    }
    return 1
}

function is_hex_digit(c) {
    return (c ~ /^[0-9a-fA-F]$/)
}

function is_ident_char(c) {
    return (c ~ /^[a-zA-Z0-9_-]$/)
}

function check_hex_colors(val, base_line,    len, i, c, prev, j, hlen, nextc, token) {
    len = length(val)
    for (i = 1; i <= len; i++) {
        c = substr(val, i, 1)
        if (c == "#") {
            prev = (i > 1) ? substr(val, i - 1, 1) : ""
            if (prev != "" && is_ident_char(prev)) continue
            j = i + 1
            hlen = 0
            while (j <= len && is_hex_digit(substr(val, j, 1))) {
                hlen++
                j++
            }
            nextc = (j <= len) ? substr(val, j, 1) : ""
            if ((hlen == 3 || hlen == 4 || hlen == 6 || hlen == 8) && (nextc == "" || !is_ident_char(nextc))) {
                token = substr(val, i, hlen + 1)
                emit(base_line + count_newlines(substr(val, 1, i - 1)),
                    "hardcoded hex color \"" token "\" is forbidden in app src/index.css (use var(--ae-*) tokens)")
                i = j - 1
            }
        }
    }
}

function check_legacy_aliases(text, base_line,    s, off, tok) {
    s = text
    off = 0
    while (match(s, /(^|[^a-zA-Z0-9_-])(--bg-base|--accent-primary|--text-primary)([^a-zA-Z0-9_-]|$)/)) {
        tok = substr(s, RSTART, RLENGTH)
        gsub(/^[^-]+/, "", tok)
        gsub(/[^a-zA-Z0-9_-]+$/, "", tok)
        emit(base_line + count_newlines(substr(text, 1, off + RSTART - 1)),
            "legacy Console CSS alias \"" tok "\" is forbidden (use canonical --ae-* tokens)")
        off += RSTART + RLENGTH - 1
        s = substr(s, RSTART + RLENGTH)
        if (substr(text, off, 1) ~ /[^a-zA-Z0-9_-]/) {
            s = substr(text, off, 1) s
            off--
        }
    }
}

function check_legacy_classes(text, base_line,    s, off, tok) {
    s = text
    off = 0
    while (match(s, /\.(cyber-input|cat-pill|summary-card)([^a-zA-Z0-9_-]|$)/)) {
        tok = substr(s, RSTART, RLENGTH)
        gsub(/[^a-zA-Z0-9_.-]+$/, "", tok)
        emit(base_line + count_newlines(substr(text, 1, off + RSTART - 1)),
            "legacy Console CSS class \"" tok "\" is forbidden (use Tailwind utilities and @aerial/ui)")
        off += RSTART + RLENGTH - 1
        s = substr(s, RSTART + RLENGTH)
        if (substr(text, off, 1) ~ /[^a-zA-Z0-9_-]/) {
            s = substr(text, off, 1) s
            off--
        }
    }
}

function check_important(text, base_line, rm,    low, s, off) {
    if (rm > 0) return
    low = tolower(text)
    s = low
    off = 0
    while (match(s, /![ \t\r\n]*important([^a-z0-9_-]|$)/)) {
        emit(base_line + count_newlines(substr(low, 1, off + RSTART - 1)),
            "!important is forbidden outside @media (prefers-reduced-motion: reduce) blocks")
        off += RSTART + RLENGTH - 1
        s = substr(s, RSTART + RLENGTH)
    }
}

function check_prelude(text, base_line,    t, s, off, tok) {
    t = trim(text)
    if (t == "") return
    if (substr(t, 1, 1) != "@") {
        s = text
        off = 0
        while (match(s, /\.ae-[a-zA-Z0-9_-]+/)) {
            tok = substr(s, RSTART, RLENGTH)
            emit(base_line + count_newlines(substr(text, 1, off + RSTART - 1)),
                "custom \".ae-*\" selector \"" tok "\" is forbidden in app src/index.css (owned by @aerial/ui)")
            off += RSTART + RLENGTH - 1
            s = substr(s, RSTART + RLENGTH)
        }
        check_legacy_classes(text, base_line)
    }
    check_legacy_aliases(text, base_line)
    check_important(text, base_line, rm_depth)
}

function check_color_literals(val, val_line,    low, s, off, mstart, lead_len, fn_call, close_pos) {
    check_hex_colors(val, val_line)

    low = tolower(val)
    s = low
    off = 0
    while (match(s, /(^|[^a-z0-9_-])(rgb|rgba|hsl|hsla)[ \t\r\n]*\([ \t\r\n]*([0-9]|\.[0-9])/)) {
        mstart = RSTART
        fn_call = substr(s, RSTART, RLENGTH)
        lead_len = 0
        if (substr(fn_call, 1, 1) ~ /[^a-z]/) {
            lead_len = 1
            fn_call = substr(fn_call, 2)
        }
        close_pos = index(substr(val, off + mstart + lead_len), ")")
        if (close_pos > 0) {
            fn_call = substr(val, off + mstart + lead_len, close_pos)
        } else {
            fn_call = substr(val, off + mstart + lead_len, RLENGTH - lead_len) "..."
        }
        gsub(/[ \t\r\n]+/, " ", fn_call)
        emit(val_line + count_newlines(substr(low, 1, off + mstart + lead_len - 1)),
            "hardcoded color function \"" fn_call "\" is forbidden in app src/index.css (use var(--ae-*) or rgb(var(--ae-*-rgb) / alpha))")
        off += RSTART + RLENGTH - 1
        s = substr(s, RSTART + RLENGTH)
    }
}

function check_apply(text, base_line,    low, body, body_line, color_body, s, off, tok, tok_line, base_tok) {
    low = tolower(text)
    if (!match(low, /^[ \t\r\n]*@apply[ \t\r\n]+/)) return
    body = substr(text, RLENGTH + 1)
    body_line = base_line + count_newlines(substr(text, 1, RLENGTH))

    # Tailwind arbitrary values encode spaces as '_', which would otherwise act as ident chars
    # adjacent to #hex or rgb()/hsl() literals.
    color_body = body
    gsub(/_/, " ", color_body)

    check_legacy_aliases(body, body_line)
    check_color_literals(color_body, body_line)
    check_important(body, body_line, rm_depth)

    s = body
    off = 0
    while (match(s, /[^ \t\r\n]+/)) {
        tok = substr(s, RSTART, RLENGTH)
        tok_line = body_line + count_newlines(substr(body, 1, off + RSTART - 1))

        base_tok = tok
        sub(/^.*:/, "", base_tok)
        gsub(/^!+|!+$/, "", base_tok)
        if (base_tok ~ /^(cyber-input|cat-pill|summary-card)$/) {
            emit(tok_line,
                "legacy Console CSS class \"" base_tok "\" is forbidden in @apply (use Tailwind utilities and @aerial/ui)")
        }

        if (rm_depth == 0 && tolower(tok) != "!important" && tok != "!") {
            if (tok ~ /!$/ || tok ~ /(^|:)!/) {
                emit(tok_line,
                    "Tailwind important modifier \"" tok "\" in @apply is forbidden outside @media (prefers-reduced-motion: reduce) blocks")
            }
        }

        off += RSTART + RLENGTH - 1
        s = substr(s, RSTART + RLENGTH)
    }
}

function check_declaration(text, base_line,    t, s, off, tok, colon_pos, val, val_line) {
    t = trim(text)
    if (t == "") return
    if (substr(t, 1, 1) == "@") {
        check_apply(text, base_line)
        return
    }

    s = text
    off = 0
    while (match(s, /(^|[^a-zA-Z0-9_-])--ae-[a-zA-Z0-9_-]*[ \t\r\n]*:/)) {
        tok = substr(s, RSTART, RLENGTH)
        gsub(/^[^-]+/, "", tok)
        gsub(/[ \t\r\n]*:$/, "", tok)
        emit(base_line + count_newlines(substr(text, 1, off + RSTART - 1)),
            "custom \"--ae-*\" declaration \"" tok ":\" is forbidden in app src/index.css (apps consume tokens from web/theme/ and web/ui/)")
        off += RSTART + RLENGTH - 1
        s = substr(s, RSTART + RLENGTH)
    }

    check_legacy_aliases(text, base_line)
    check_legacy_classes(text, base_line)
    check_important(text, base_line, rm_depth)

    colon_pos = index(text, ":")
    if (colon_pos > 0) {
        val = substr(text, colon_pos + 1)
        val_line = base_line + count_newlines(substr(text, 1, colon_pos))
        check_color_literals(val, val_line)
    }
}

{
    raw = raw $0 "\n"
}

END {
    # Pass 1: strip /* ... */ comments (replaced with single space + preserved newlines)
    # and strip quoted string interiors (keeping quotes + preserved newlines).
    len = length(raw)
    clean = ""
    i = 1
    in_comment = 0
    quote = ""
    while (i <= len) {
        c = substr(raw, i, 1)
        c2 = (i < len) ? substr(raw, i + 1, 1) : ""
        if (in_comment) {
            if (c == "*" && c2 == "/") {
                in_comment = 0
                clean = clean " "
                i += 2
                continue
            }
            if (c == "\n") clean = clean "\n"
            i++
            continue
        }
        if (quote != "") {
            if (c == "\\" && i < len) {
                if (c2 == "\n") clean = clean "\n"
                i += 2
                continue
            }
            if (c == quote) {
                quote = ""
                clean = clean c
            } else if (c == "\n") {
                clean = clean "\n"
            }
            i++
            continue
        }
        if (c == "/" && c2 == "*") {
            in_comment = 1
            i += 2
            continue
        }
        if (c == "\"" || c == "\047") {
            quote = c
            clean = clean c
            i++
            continue
        }
        clean = clean c
        i++
    }

    # Pass 2: walk cleaned CSS tracking brace depth and @media (prefers-reduced-motion: reduce).
    errors = 0
    depth = 0
    rm_depth = 0
    cur_line = 1
    stmt = ""
    stmt_line = 1
    clen = length(clean)
    for (i = 1; i <= clen; i++) {
        c = substr(clean, i, 1)
        if (c == "{") {
            check_prelude(stmt, stmt_line)
            rm = is_reduced_motion_media(stmt)
            stack[++depth] = rm
            if (rm) rm_depth++
            stmt = ""
            stmt_line = cur_line
        } else if (c == "}") {
            check_declaration(stmt, stmt_line)
            if (depth > 0) {
                if (stack[depth]) rm_depth--
                depth--
            }
            stmt = ""
            stmt_line = cur_line
        } else if (c == ";") {
            check_declaration(stmt, stmt_line)
            stmt = ""
            stmt_line = cur_line
        } else {
            stmt = stmt c
            if (c == "\n") cur_line++
        }
    }
    if (trim(stmt) != "") {
        check_declaration(stmt, stmt_line)
    }
    exit (errors > 0 ? 1 : 0)
}
