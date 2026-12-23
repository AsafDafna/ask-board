package markdown

import (
	"html"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

var (
	boldRe    = regexp.MustCompile(`\*\*([^\s*]|[^\s*].*?[^\s*])\*\*`)
	codeRe    = regexp.MustCompile("`[^`]*`")
	holeRe    = regexp.MustCompile("\x00(\\d+)\x00")
	bulletRe  = regexp.MustCompile(`^[-*] +(.*)$`)
	numberRe  = regexp.MustCompile(`^(\d+)\. +(.*)$`)
	dividerRe = regexp.MustCompile(`^\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?$`)
	linkRe    = regexp.MustCompile(`\[([^\]]+)\]\(((?:https?://|mailto:)(?:[^\s()\x00]|\([^\s()\x00]*\))+)\)`)
	anchorRe  = regexp.MustCompile(`<a href="([^"]*)"[^>]*>(.*?)</a>`)
	tagRe     = regexp.MustCompile(`<[^>]*>`)
	hostRe    = regexp.MustCompile(`(?:[\p{L}\p{M}\p{N}_-]+\.)+([\p{L}\p{M}\p{N}]+)`)
)

// hostEndings holds common ones only, so that other text with a dot, such as "M.Sc." or "photos.zip", keeps its link.
var hostEndings = []string{"com", "net", "org", "edu", "gov", "info", "biz", "io", "app", "dev", "co", "il", "uk", "us", "eu", "de", "fr"}

// Render turns the Markdown subset into HTML. Every character of the source is
// escaped before any tag is added, so no raw HTML can pass.
func Render(src string) string { return render(src, false) }

// RenderDraft renders a text that goes out as written: it formats links, keeps
// line breaks and leaves code marks alone. Each line is its own element,
// because T3's annotations comment on whole elements.
func RenderDraft(src string) string { return render(src, true) }

// Plain gives a draft for a field that takes no formatting: it drops the marks
// that RenderDraft turns into formatting and changes nothing else.
func Plain(src string) string {
	lines := split(src)
	var out []string
	for i := 0; i < len(lines); i++ {
		end := tableEnd(lines, i)
		if end == i {
			out = append(out, plainInline(lines[i]))
			continue
		}
		for _, line := range append([]string{lines[i]}, lines[i+2:end]...) {
			row := cells(line)
			for j := range row {
				row[j] = plainInline(row[j])
			}
			out = append(out, strings.Join(row, " | "))
		}
		i = end - 1
	}
	return strings.Join(out, "\n")
}

func plainInline(s string) string {
	s = anchorRe.ReplaceAllStringFunc(inline(s, true), func(a string) string {
		m := anchorRe.FindStringSubmatch(a)
		if address := strings.TrimPrefix(m[1], "mailto:"); address != tagRe.ReplaceAllString(m[2], "") {
			return m[2] + " (" + address + ")"
		}
		return m[2]
	})
	return html.UnescapeString(tagRe.ReplaceAllString(s, ""))
}

func split(src string) []string {
	return strings.Split(strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\x00", ""), "\n")
}

// tableEnd returns the line after the table that starts at line i, or i when no table starts there.
func tableEnd(lines []string, i int) int {
	if i+1 >= len(lines) || !strings.Contains(lines[i], "|") || !strings.Contains(lines[i+1], "|") || !dividerRe.MatchString(strings.TrimSpace(lines[i+1])) {
		return i
	}
	end := i + 2
	for end < len(lines) && strings.Contains(lines[end], "|") {
		end++
	}
	return end
}

func render(src string, draft bool) string {
	lines := split(src)
	var blocks, para []string
	flush := func() {
		switch {
		case len(para) == 0:
			return
		case draft && len(para) > 1:
			for i, line := range para {
				para[i] = "<span>" + inline(line, draft) + "</span>"
			}
			blocks = append(blocks, "<p>"+strings.Join(para, "<br>")+"</p>")
		default:
			blocks = append(blocks, "<p>"+inline(strings.Join(para, " "), draft)+"</p>")
		}
		para = nil
	}
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		switch {
		case line == "":
			flush()
		case !draft && strings.HasPrefix(line, "```"):
			flush()
			var code []string
			for i++; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "```"); i++ {
				code = append(code, lines[i])
			}
			blocks = append(blocks, "<pre><code>"+html.EscapeString(strings.Join(code, "\n"))+"</code></pre>")
		case tableEnd(lines, i) > i:
			flush()
			end := tableEnd(lines, i)
			blocks = append(blocks, table(line, lines[i+2:end], draft))
			i = end - 1
		case bulletRe.MatchString(line), numberRe.MatchString(line):
			flush()
			re, tag := bulletRe, "ul"
			if numberRe.MatchString(line) {
				re, tag = numberRe, "ol"
			}
			var b strings.Builder
			b.WriteString("<" + tag + ">")
			next := 1
			for ; i < len(lines); i++ {
				m := re.FindStringSubmatch(strings.TrimSpace(lines[i]))
				if m == nil {
					break
				}
				value := ""
				if tag == "ol" {
					n, _ := strconv.Atoi(m[1])
					if n != next {
						value = ` value="` + m[1] + `"`
					}
					next = n + 1
				}
				b.WriteString("<li" + value + ">" + inline(m[len(m)-1], draft) + "</li>")
			}
			i--
			b.WriteString("</" + tag + ">")
			blocks = append(blocks, b.String())
		default:
			para = append(para, line)
		}
	}
	flush()
	return strings.Join(blocks, "\n")
}

func table(header string, rows []string, draft bool) string {
	var b strings.Builder
	b.WriteString("<table><thead><tr>")
	for _, c := range cells(header) {
		b.WriteString("<th>" + inline(c, draft) + "</th>")
	}
	b.WriteString("</tr></thead><tbody>")
	for _, r := range rows {
		b.WriteString("<tr>")
		for _, c := range cells(r) {
			b.WriteString("<td>" + inline(c, draft) + "</td>")
		}
		b.WriteString("</tr>")
	}
	b.WriteString("</tbody></table>")
	return b.String()
}

func cells(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimSuffix(strings.TrimPrefix(line, "|"), "|")
	parts := strings.Split(line, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// inline escapes first. Code spans and link tags are then swapped for NUL
// placeholders (the source has no NUL) so the bold rule cannot touch them.
func inline(s string, draft bool) string {
	s = html.EscapeString(s)
	var held []string
	hold := func(tag string) string {
		held = append(held, tag)
		return "\x00" + strconv.Itoa(len(held)-1) + "\x00"
	}
	if draft {
		s = linkRe.ReplaceAllStringFunc(s, func(link string) string {
			m := linkRe.FindStringSubmatch(link)
			text, href := m[1], m[2]
			if showsOtherAddress(html.UnescapeString(text), html.UnescapeString(href)) {
				return link
			}
			return hold(`<a href="`+href+`" target="_blank" rel="noopener noreferrer">`) + text + "</a>"
		})
	} else {
		s = codeRe.ReplaceAllStringFunc(s, func(code string) string {
			return hold("<code>" + strings.Trim(code, "`") + "</code>")
		})
	}
	s = boldRe.ReplaceAllString(s, "<strong>$1</strong>")
	return holeRe.ReplaceAllStringFunc(s, func(m string) string {
		n, _ := strconv.Atoi(strings.Trim(m, "\x00"))
		return held[n]
	})
}

// showsOtherAddress judges a link's text as the reader sees it, without bold marks and invisible characters.
// It does not see an address that the text forms only together with the words around the link.
func showsOtherAddress(text, target string) bool {
	text = strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point) {
			return -1
		}
		return r
	}, strings.ReplaceAll(text, "**", ""))
	if strings.Contains(text, "://") || strings.Contains(text, "@") {
		return text != strings.TrimPrefix(target, "mailto:")
	}
	u, err := url.Parse(target)
	for _, m := range hostRe.FindAllStringSubmatch(strings.ToLower(text), -1) {
		if !slices.Contains(hostEndings, m[1]) {
			continue
		}
		// The shown host may be the opened one, with or without www, or a parent domain of it.
		if err != nil || !strings.HasSuffix(".www."+strings.ToLower(u.Hostname()), "."+m[0]) {
			return true
		}
	}
	return false
}
