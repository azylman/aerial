function count_newlines(s,    n, p) {
    n = 0
    while ((p = index(s, "\n")) > 0) {
        n++
        s = substr(s, p + 1)
    }
    return n
}

function emit(line, msg) {
    printf "🚨 [Aerial Verify] %s:%d: %s\n", file, line, msg > "/dev/stderr"
    errors++
}

function is_hex_digit(c) {
    return (c ~ /^[0-9a-fA-F]$/)
}

function is_ident_char(c) {
    return (c ~ /^[a-zA-Z0-9_-]$/)
}

function is_decimal_only(s) {
    return (s ~ /^[0-9]+$/)
}

function is_prose_ref_prefix(text, pos,    win) {
    win = (pos > 24) ? substr(text, pos - 24, 24) : substr(text, 1, pos - 1)
    return (tolower(win) ~ /(^|[^a-z0-9_-])(pr|order|issue|ticket|task|run|build|step|chunk|item|case|ref|no\.?)[ \t]+$/)
}

function is_regex_start(prev_non_ws) {
    return (prev_non_ws == "" || index("=(,[!&|?:;{}~^", prev_non_ws) > 0)
}

function check_color_literals(text, str_text,    norm, norm_str, len, i, c, sc, prev, j, k, hlen, nextc, after_ws, digits, token, low, s, off, mstart, lead_len, fn_call, close_pos, bdepth, in_tw_bracket, prev_b) {
    # Normalize '_' to ' ' only inside Tailwind arbitrary value brackets (e.g. bg-[...], shadow-[...])
    # so JS identifiers like parse_rgb(1, 2, 3) are never split.
    len = length(text)
    norm = ""
    norm_str = ""
    bdepth = 0
    in_tw_bracket = 0
    for (i = 1; i <= len; i++) {
        c = substr(text, i, 1)
        sc = substr(str_text, i, 1)
        if (c == "[") {
            prev_b = (i > 1) ? substr(text, i - 1, 1) : ""
            if (bdepth == 0 && (prev_b == "-" || prev_b == ":")) {
                in_tw_bracket = 1
            }
            bdepth++
            norm = norm c
            norm_str = norm_str sc
        } else if (c == "]") {
            if (bdepth > 0) bdepth--
            if (bdepth == 0) in_tw_bracket = 0
            norm = norm c
            norm_str = norm_str sc
        } else if (in_tw_bracket && c == "_") {
            norm = norm " "
            norm_str = norm_str (sc == "_" ? " " : sc)
        } else {
            norm = norm c
            norm_str = norm_str sc
        }
    }

    # Check #hex literals across strings and JSX text; skip JS private fields
    # (this.#foo or outside-string declarations like `#abc = 1;`, `#abc();`).
    for (i = 1; i <= len; i++) {
        c = substr(norm, i, 1)
        if (c == "#") {
            prev = (i > 1) ? substr(norm, i - 1, 1) : ""
            if (prev != "" && (is_ident_char(prev) || prev == ".")) continue
            j = i + 1
            hlen = 0
            while (j <= len && is_hex_digit(substr(norm, j, 1))) {
                hlen++
                j++
            }
            nextc = (j <= len) ? substr(norm, j, 1) : ""
            if ((hlen == 3 || hlen == 4 || hlen == 6 || hlen == 8) && (nextc == "" || !is_ident_char(nextc))) {
                if (substr(norm_str, i, 1) != "#") {
                    k = j
                    while (k <= len && (substr(norm, k, 1) == " " || substr(norm, k, 1) == "\t")) k++
                    after_ws = (k <= len) ? substr(norm, k, 1) : ""
                    if (after_ws == "=" || after_ws == "(" || after_ws == ";" || after_ws == ":") {
                        i = j - 1
                        continue
                    }
                }
                digits = substr(norm, i + 1, hlen)
                # Ignore prose reference numbers such as "PR #412" or "Order #4819".
                if ((hlen == 3 || hlen == 4) && is_decimal_only(digits) && is_prose_ref_prefix(norm, i)) {
                    i = j - 1
                    continue
                }
                token = substr(norm, i, hlen + 1)
                # web/ui/src/lib/useAerialTheme.ts is the canonical TypeScript source for
                # <meta name="theme-color">, which requires literal hex theme colors.
                if (file == "web/ui/src/lib/useAerialTheme.ts" && (tolower(token) == "#171324" || tolower(token) == "#ebe5da")) {
                    i = j - 1
                    continue
                }
                emit(1 + count_newlines(substr(norm, 1, i - 1)),
                    "hardcoded hex color \"" token "\" is forbidden in TSX/TS (use Tailwind theme tokens or .svg assets)")
                i = j - 1
            }
        }
    }

    # Check rgb/rgba/hsl/hsla/oklch/oklab/lch/lab numeric color functions
    low = tolower(norm)
    s = low
    off = 0
    while (match(s, /(^|[^a-z0-9_-])(rgb|rgba|hsl|hsla|oklch|oklab|lch|lab)[ \t\r\n]*\([ \t\r\n]*([0-9]|\.[0-9])/)) {
        mstart = RSTART
        fn_call = substr(s, RSTART, RLENGTH)
        lead_len = 0
        if (substr(fn_call, 1, 1) ~ /[^a-z]/) {
            lead_len = 1
            fn_call = substr(fn_call, 2)
        }
        close_pos = index(substr(norm, off + mstart + lead_len), ")")
        if (close_pos > 0) {
            fn_call = substr(norm, off + mstart + lead_len, close_pos)
        } else {
            fn_call = substr(norm, off + mstart + lead_len, RLENGTH - lead_len) "..."
        }
        gsub(/[ \t\r\n]+/, " ", fn_call)
        emit(1 + count_newlines(substr(low, 1, off + mstart + lead_len - 1)),
            "hardcoded color function \"" fn_call "\" is forbidden in TSX/TS (use Tailwind theme tokens or var(--ae-*-rgb))")
        off += RSTART + RLENGTH - 1
        s = substr(s, RSTART + RLENGTH)
    }
}

function check_font_arbitrary(text,    s, off, tok) {
    s = text
    off = 0
    while (match(s, /font-\[["\047]/)) {
        tok = substr(s, RSTART, RLENGTH)
        emit(1 + count_newlines(substr(text, 1, off + RSTART - 1)),
            "hardcoded Tailwind arbitrary font override \"" tok "...]\" is forbidden (use font-sans or font-mono)")
        off += RSTART + RLENGTH - 1
        s = substr(s, RSTART + RLENGTH)
    }
}

function check_arbitrary_radii(text,    s, off, tok, lead_len, open_pos, val) {
    s = text
    off = 0
    while (match(s, /(^|[^a-zA-Z0-9_-])rounded(-(t|r|b|l|tl|tr|br|bl|s|e|ss|se|es|ee))?-\[[^\]]+\]/)) {
        tok = substr(s, RSTART, RLENGTH)
        lead_len = 0
        if (substr(tok, 1, 1) ~ /[^a-zA-Z0-9_-]/) {
            lead_len = 1
            tok = substr(tok, 2)
        }
        open_pos = index(tok, "[")
        val = substr(tok, open_pos + 1, length(tok) - open_pos - 1)
        if (val != "inherit") {
            emit(1 + count_newlines(substr(text, 1, off + RSTART + lead_len - 1)),
                "arbitrary border-radius utility \"" tok "\" is forbidden in TSX/TS (use Tailwind rounded-* scale tokens or rounded-[inherit])")
        }
        off += RSTART + RLENGTH - 1
        s = substr(s, RSTART + RLENGTH)
    }
}

function check_tailwind_palette(text,    pal, s, off, tok, lead_len) {
    pal = "(slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose)"

    s = text
    off = 0
    while (match(s, "(^|[^a-zA-Z0-9_-])(bg|text|border|border-[tblrxyse]|ring|ring-offset|outline|fill|stroke|from|via|to|decoration|accent|caret|divide|placeholder|shadow|drop-shadow|inset-ring|inset-shadow)-" pal "-(50|100|200|300|400|500|600|700|800|900|950)([^a-zA-Z0-9_-]|$)")) {
        tok = substr(s, RSTART, RLENGTH)
        lead_len = 0
        if (substr(tok, 1, 1) ~ /[^a-zA-Z0-9_-]/) {
            lead_len = 1
            tok = substr(tok, 2)
        }
        if (substr(tok, length(tok), 1) ~ /[^a-zA-Z0-9_-]/) {
            tok = substr(tok, 1, length(tok) - 1)
        }
        emit(1 + count_newlines(substr(text, 1, off + RSTART + lead_len - 1)),
            "raw Tailwind palette color utility \"" tok "\" is forbidden in TSX/TS (use semantic @aerial/ui theme tokens)")
        off += RSTART + RLENGTH - 1
        s = substr(s, RSTART + RLENGTH)
        if (off > 0 && substr(text, off, 1) ~ /[^a-zA-Z0-9_-]/) {
            s = substr(text, off, 1) s
            off--
        }
    }

    s = text
    off = 0
    while (match(s, "var[ \t\r\n]*\\([ \t\r\n]*--color-" pal "-[a-zA-Z0-9_-]*([^a-zA-Z0-9_-]|$)")) {
        tok = substr(s, RSTART, RLENGTH)
        sub(/^var[ \t\r\n]*\([ \t\r\n]*/, "", tok)
        gsub(/[^a-zA-Z0-9_-]+$/, "", tok)
        emit(1 + count_newlines(substr(text, 1, off + RSTART - 1)),
            "raw Tailwind palette CSS variable \"var(" tok ")\" is forbidden in TSX/TS (use semantic --ae-* tokens)")
        off += RSTART + RLENGTH - 1
        s = substr(s, RSTART + RLENGTH)
    }
}

function check_dom_style_mutations(text,    s, off, tok, prop) {
    s = text
    off = 0
    while (match(s, /(\.|\?\.)[ \t\r\n]*style(\.|\?\.)[ \t\r\n]*(color|background|backgroundColor|borderColor|boxShadow|fill|stroke|fontFamily)[ \t\r\n]*=([^=]|$)/)) {
        tok = substr(s, RSTART, RLENGTH)
        prop = tok
        sub(/^(\.|\?\.)[ \t\r\n]*style(\.|\?\.)[ \t\r\n]*/, "", prop)
        sub(/[ \t\r\n]*=.*$/, "", prop)
        emit(1 + count_newlines(substr(text, 1, off + RSTART - 1)),
            "imperative DOM style mutation \"style." prop " = ...\" is forbidden in TSX/TS (use Tailwind classes and CSS custom properties)")
        off += RSTART + RLENGTH - 1
        s = substr(s, RSTART + RLENGTH)
    }
}

function check_legacy_vars(text,    s, off, tok) {
    s = text
    off = 0
    while (match(s, /var[ \t\r\n]*\([ \t\r\n]*(--bg-[a-zA-Z0-9_-]*|--text-[a-zA-Z0-9_-]*|--accent-[a-zA-Z0-9_-]*|--border-glow[a-zA-Z0-9_-]*|--card-elevated|--font-main|--font-heading|--pill-active-[a-zA-Z0-9_-]*|--nav-backdrop|--tab-track-[a-zA-Z0-9_-]*|--ae-inset-fill|--ae-subtle-ink|--ae-segmented-[a-zA-Z0-9_-]*)([^a-zA-Z0-9_-]|$)/)) {
        tok = substr(s, RSTART, RLENGTH)
        sub(/^var[ \t\r\n]*\([ \t\r\n]*/, "", tok)
        gsub(/[^a-zA-Z0-9_-]+$/, "", tok)
        emit(1 + count_newlines(substr(text, 1, off + RSTART - 1)),
            "legacy CSS variable reference \"var(" tok ")\" is forbidden in TSX/TS (use canonical --ae-* tokens)")
        off += RSTART + RLENGTH - 1
        s = substr(s, RSTART + RLENGTH)
        if (off > 0 && substr(text, off, 1) ~ /[^a-zA-Z0-9_-]/) {
            s = substr(text, off, 1) s
            off--
        }
    }
}

function is_banned_visual_prop(name) {
    return (name == "color" || name == "background" || name == "backgroundColor" ||
            name == "borderColor" || name == "fill" || name == "stroke" ||
            name == "fontFamily" || name == "boxShadow")
}

function scan_style_body(text, body_start, base_line,    tlen, p, ch, quote, obj_depth, paren_depth, bracket_depth, expect_key, key, kstart, kline, nextc, c2) {
    tlen = length(text)
    p = body_start
    obj_depth = 1
    paren_depth = 0
    bracket_depth = 0
    expect_key = 1
    line = base_line

    while (p <= tlen && obj_depth > 0) {
        ch = substr(text, p, 1)
        if (ch == "\n") {
            line++
            p++
            continue
        }
        if (ch ~ /^[ \t\r]$/) {
            p++
            continue
        }
        # Skip string/template literals
        if (ch == "\"" || ch == "\047" || ch == "`") {
            quote = ch
            kstart = p
            kline = line
            key = ""
            p++
            while (p <= tlen) {
                sc = substr(text, p, 1)
                if (sc == "\n") line++
                if (sc == "\\" && p < tlen) {
                    if (substr(text, p + 1, 1) == "\n") line++
                    key = key sc substr(text, p + 1, 1)
                    p += 2
                    continue
                }
                if (sc == quote) {
                    p++
                    break
                }
                key = key sc
                p++
            }
            if (expect_key) {
                while (p <= tlen && substr(text, p, 1) ~ /^[ \t\r\n]$/) {
                    if (substr(text, p, 1) == "\n") line++
                    p++
                }
                if (p <= tlen && substr(text, p, 1) == ":") {
                    if (is_banned_visual_prop(key)) {
                        emit(kline,
                            "visual CSS property \"" key "\" is forbidden in inline style={{ ... }} (use Tailwind utilities and @aerial/ui tokens)")
                    }
                    expect_key = 0
                    p++
                }
            }
            continue
        }
        if (expect_key) {
            # Spread syntax (...expr)
            if (substr(text, p, 3) == "...") {
                p += 3
                expect_key = 0
                continue
            }
            if (ch == "}") {
                obj_depth--
                expect_key = 0
                p++
                continue
            }
            if (ch ~ /^[a-zA-Z_$]$/) {
                kstart = p
                kline = line
                key = ""
                while (p <= tlen && substr(text, p, 1) ~ /^[a-zA-Z0-9_$]$/) {
                    key = key substr(text, p, 1)
                    p++
                }
                while (p <= tlen && substr(text, p, 1) ~ /^[ \t\r\n]$/) {
                    if (substr(text, p, 1) == "\n") line++
                    p++
                }
                nextc = (p <= tlen) ? substr(text, p, 1) : ""
                c2 = (p + 1 <= tlen) ? substr(text, p + 1, 1) : ""
                if (nextc == ":" && c2 != ":") {
                    if (is_banned_visual_prop(key)) {
                        emit(kline,
                            "visual CSS property \"" key "\" is forbidden in inline style={{ ... }} (use Tailwind utilities and @aerial/ui tokens)")
                    }
                    expect_key = 0
                    p++
                    continue
                }
                if (obj_depth == 1 && (nextc == "," || nextc == "}")) {
                    if (is_banned_visual_prop(key)) {
                        emit(kline,
                            "visual CSS property \"" key "\" is forbidden in inline style={{ ... }} (use Tailwind utilities and @aerial/ui tokens)")
                    }
                    expect_key = 0
                    continue
                }
                expect_key = 0
                continue
            }
            expect_key = 0
            continue
        }

        if (ch == "{") {
            obj_depth++
            expect_key = 1
        } else if (ch == "}") {
            obj_depth--
        } else if (ch == "(") {
            paren_depth++
        } else if (ch == ")") {
            if (paren_depth > 0) paren_depth--
        } else if (ch == "[") {
            bracket_depth++
        } else if (ch == "]") {
            if (bracket_depth > 0) bracket_depth--
        } else if (ch == "," && paren_depth == 0 && bracket_depth == 0) {
            expect_key = 1
        }
        p++
    }
}

function check_inline_styles(text,    s, off, mstart, mlen, body_start, base_line) {
    s = text
    off = 0
    while (match(s, /(^|[^a-zA-Z0-9_$-])style[ \t\r\n]*=[ \t\r\n]*\{[ \t\r\n]*\{/)) {
        mstart = RSTART
        mlen = RLENGTH
        body_start = off + mstart + mlen
        base_line = 1 + count_newlines(substr(text, 1, body_start - 1))
        scan_style_body(text, body_start, base_line)
        off += mstart + mlen - 1
        s = substr(text, off + 1)
    }
}

{
    raw = raw $0 "\n"
}

END {
    # Pass 1: strip // and /* ... */ comments while preserving string/template literals and newlines.
    # Also build str_only with identical length/newlines where only string/template interiors remain.
    len = length(raw)
    clean = ""
    str_only = ""
    i = 1
    in_line_comment = 0
    in_block_comment = 0
    quote = ""
    in_regex = 0
    in_regex_class = 0
    prev_non_ws = ""
    while (i <= len) {
        c = substr(raw, i, 1)
        c2 = (i < len) ? substr(raw, i + 1, 1) : ""
        if (in_line_comment) {
            if (c == "\n") {
                in_line_comment = 0
                clean = clean "\n"
                str_only = str_only "\n"
            }
            i++
            continue
        }
        if (in_block_comment) {
            if (c == "*" && c2 == "/") {
                in_block_comment = 0
                clean = clean " "
                str_only = str_only " "
                i += 2
                continue
            }
            if (c == "\n") {
                clean = clean "\n"
                str_only = str_only "\n"
            }
            i++
            continue
        }
        if (quote != "") {
            if (c == "\\" && i < len) {
                clean = clean c c2
                str_only = str_only c c2
                i += 2
                continue
            }
            clean = clean c
            str_only = str_only c
            if (c == quote) {
                quote = ""
                prev_non_ws = c
            }
            i++
            continue
        }
        if (in_regex) {
            if (c == "\\" && i < len) {
                clean = clean c c2
                str_only = str_only (c == "\n" ? "\n" : " ") (c2 == "\n" ? "\n" : " ")
                i += 2
                continue
            }
            clean = clean c
            str_only = str_only (c == "\n" ? "\n" : " ")
            if (c == "\n") {
                in_regex = 0
                in_regex_class = 0
            } else if (c == "[" && !in_regex_class) {
                in_regex_class = 1
            } else if (c == "]" && in_regex_class) {
                in_regex_class = 0
            } else if (c == "/" && !in_regex_class) {
                in_regex = 0
                prev_non_ws = "/"
            }
            i++
            continue
        }
        if (c == "/" && c2 == "/") {
            in_line_comment = 1
            i += 2
            continue
        }
        if (c == "/" && c2 == "*") {
            in_block_comment = 1
            i += 2
            continue
        }
        if (c == "/" && is_regex_start(prev_non_ws)) {
            in_regex = 1
            clean = clean c
            str_only = str_only " "
            i++
            continue
        }
        if (c == "\"" || c == "\047" || c == "`") {
            quote = c
            clean = clean c
            str_only = str_only c
            i++
            continue
        }
        clean = clean c
        str_only = str_only (c == "\n" ? "\n" : " ")
        if (c !~ /^[ \t\r\n]$/) prev_non_ws = c
        i++
    }

    errors = 0
    check_color_literals(clean, str_only)
    check_font_arbitrary(clean)
    check_arbitrary_radii(clean)
    check_tailwind_palette(str_only)
    check_legacy_vars(clean)
    check_inline_styles(clean)
    check_dom_style_mutations(clean)
    exit (errors > 0 ? 1 : 0)
}
