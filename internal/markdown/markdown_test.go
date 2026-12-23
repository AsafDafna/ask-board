package markdown

import (
	"strings"
	"testing"
)

func TestRender(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"paragraphs", "one\ntwo\n\nthree", "<p>one two</p>\n<p>three</p>"},
		{"bold and code", "use **SQLite** in `cache.db`", "<p>use <strong>SQLite</strong> in <code>cache.db</code></p>"},
		{"no bold inside code", "`**x**`", "<p><code>**x**</code></p>"},
		{"bullets", "- a\n* b", "<ul><li>a</li><li>b</li></ul>"},
		{"numbered", "1. a\n2. b", "<ol><li>a</li><li>b</li></ol>"},
		{"numbers stay as written", "1. a\n\n2. b\n5. c\n6. d", "<ol><li>a</li></ol>\n<ol><li value=\"2\">b</li><li value=\"5\">c</li><li>d</li></ol>"},
		{"stars that are not bold", "100** and 120** (****12)", "<p>100** and 120** (****12)</p>"},
		{"dashes under a line with a pipe", "a | b\n---", "<p>a | b ---</p>"},
		{"list after text", "Options:\n- a\n- b", "<p>Options:</p>\n<ul><li>a</li><li>b</li></ul>"},
		{"fence", "```go\nx := \"<y>\"\n```", "<pre><code>x := &#34;&lt;y&gt;&#34;</code></pre>"},
		{"table", "| A | B |\n|---|---|\n| 1 | 2 |", "<table><thead><tr><th>A</th><th>B</th></tr></thead><tbody><tr><td>1</td><td>2</td></tr></tbody></table>"},
		{"script escaped", "<script>alert(1)</script>", "<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>"},
		{"html in bold escaped", "**<img src=x onerror=y>**", "<p><strong>&lt;img src=x onerror=y&gt;</strong></p>"},
		{"link stays text", "[a](https://x.org)", "<p>[a](https://x.org)</p>"},
		{"unclosed bold", "a **b", "<p>a **b</p>"},
		{"empty", "", ""},
		{"html in code span", "`<b>`", "<p><code>&lt;b&gt;</code></p>"},
		{"html around code in bold", "**<i> `<u>` <i>**", "<p><strong>&lt;i&gt; <code>&lt;u&gt;</code> &lt;i&gt;</strong></p>"},
		{"html in table cell and header", "| <a> | B |\n|---|---|\n| <b> | 'c' |", "<table><thead><tr><th>&lt;a&gt;</th><th>B</th></tr></thead><tbody><tr><td>&lt;b&gt;</td><td>&#39;c&#39;</td></tr></tbody></table>"},
		{"html in list item", "- <b>x</b>", "<ul><li>&lt;b&gt;x&lt;/b&gt;</li></ul>"},
		{"unclosed fence", "```\n<x>", "<pre><code>&lt;x&gt;</code></pre>"},
		{"fence ends paragraph", "text\n```\ncode\n```", "<p>text</p>\n<pre><code>code</code></pre>"},
		{"table ends paragraph", "text\n| A |\n|---|\n| 1 |", "<p>text</p>\n<table><thead><tr><th>A</th></tr></thead><tbody><tr><td>1</td></tr></tbody></table>"},
		{"list switch", "- a\n1. b", "<ul><li>a</li></ul>\n<ol><li>b</li></ol>"},
		{"pipe line without separator", "a | b", "<p>a | b</p>"},
		{"windows line ends", "one\r\ntwo", "<p>one two</p>"},
		{"unclosed backtick", "a `b", "<p>a `b</p>"},
		{"NUL in the source cannot forge a code placeholder", "`a` \x005\x00", "<p><code>a</code> 5</p>"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Render(c.in); got != c.want {
				t.Errorf("Render(%q)\n got: %s\nwant: %s", c.in, got, c.want)
			}
		})
	}
}

func TestDraft(t *testing.T) {
	const open = `" target="_blank" rel="noopener noreferrer">`
	cases := []struct{ name, in, html, plain string }{
		{"plain text comes back unchanged", "Hi,\n\n\n1. a < b & \"c\"\n  2 * 3 * 4\n\nBye,\nDana",
			"<p>Hi,</p>\n<ol><li>a &lt; b &amp; &#34;c&#34;</li></ol>\n<p>2 * 3 * 4</p>\n<p><span>Bye,</span><br><span>Dana</span></p>",
			"Hi,\n\n\n1. a < b & \"c\"\n  2 * 3 * 4\n\nBye,\nDana"},
		{"link", "see [the **guide**](https://x.org/a?b=1&c=(2)).",
			`<p>see <a href="https://x.org/a?b=1&amp;c=(2)` + open + `the <strong>guide</strong></a>.</p>`,
			"see the guide (https://x.org/a?b=1&c=(2))."},
		{"link that shows its own address", "[https://x.org](https://x.org) [a@x.org](mailto:a@x.org)",
			`<p><a href="https://x.org` + open + `https://x.org</a> <a href="mailto:a@x.org` + open + `a@x.org</a></p>`,
			"https://x.org a@x.org"},
		{"script link stays text", "[a](javascript:x) [b](data:text/html,x)",
			"<p>[a](javascript:x) [b](data:text/html,x)</p>", "[a](javascript:x) [b](data:text/html,x)"},
		{"quote cannot leave the href", `[a](https://x.org/"onclick="x)`,
			`<p><a href="https://x.org/&#34;onclick=&#34;x` + open + `a</a></p>`, `a (https://x.org/"onclick="x)`},
		{"marks inside an address stay in it", "[a](https://x.org/**b**)",
			`<p><a href="https://x.org/**b**` + open + `a</a></p>`, "a (https://x.org/**b**)"},
		{"link text that is another address stays as written", "[https://a.org](https://b.org) [a@x.org](mailto:b@x.org)",
			"<p>[https://a.org](https://b.org) [a@x.org](mailto:b@x.org)</p>", "[https://a.org](https://b.org) [a@x.org](mailto:b@x.org)"},
		{"link text that is its own address in bold", "[**https://x.org**](https://x.org)",
			`<p><a href="https://x.org` + open + `<strong>https://x.org</strong></a></p>`, "https://x.org"},
		{"table", "| A | B |\n|---|---|\n| **1** | 2 |\n| **x | y** |\nend",
			"<table><thead><tr><th>A</th><th>B</th></tr></thead><tbody><tr><td><strong>1</strong></td><td>2</td></tr><tr><td>**x</td><td>y**</td></tr></tbody></table>\n<p>end</p>",
			"A | B\n1 | 2\n**x | y**\nend"},
		{"code marks stay as written", "run\n```npm i```\nצ`ק וג`ינס",
			"<p><span>run</span><br><span>```npm i```</span><br><span>צ`ק וג`ינס</span></p>", "run\n```npm i```\nצ`ק וג`ינס"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := RenderDraft(c.in); got != c.html {
				t.Errorf("RenderDraft(%q)\n got: %s\nwant: %s", c.in, got, c.html)
			}
			if got := Plain(c.in); got != c.plain {
				t.Errorf("Plain(%q)\n got: %q\nwant: %q", c.in, got, c.plain)
			}
		})
	}
}

func TestDraftLinkMustOpenTheAddressItShows(t *testing.T) {
	cases := []struct {
		name, text, target string
		link               bool
	}{
		{"marks inside the scheme", "https:**//a.org**", "https://b.org", false},
		{"an invisible character inside the scheme", "https:\u200b//a.org", "https://b.org", false},
		{"an invisible character that is no format character", "a.\ufe0forg", "https://b.org", false},
		{"another host with a path", "a.co.il/login", "https://b.org/login", false},
		{"another host in a sentence", "Sign in at a.org.", "https://b.org", false},
		{"another host before a hyphen", "a.org-login", "https://b.org", false},
		{"the shown host is only the user name", "a.org", "https://a.org@b.org/", false},
		{"the shown host is only the start", "a.org", "https://a.org.b.org/", false},
		{"the shown host is only the end of a name", "a.org", "https://ba.org/", false},
		{"the shown host is a short one", "www.org", "https://b.org/", false},
		{"a web host on a mail link", "a.org", "mailto:me@a.org", false},
		{"a target that does not parse", "a.org", `https://b.org\@a.org/`, false},

		{"its own host with www and another path", "www.a.org/one", "https://a.org:8080/two", true},
		{"a parent domain", "Our site, A.org", "https://team.a.org/1", true},
		{"its own host with a rare ending", "a.co.nz", "https://a.co.nz", true},
		{"a title", "M.Sc. program", "https://b.org", true},
		{"a file name", "photos.zip", "https://b.org", true},
		{"a version", "Contract v2.final", "https://b.org", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := "[" + c.text + "](" + c.target + ")"
			if got := strings.Contains(RenderDraft(src), "<a "); got != c.link {
				t.Errorf("RenderDraft(%q) has a link: %v, want %v", src, got, c.link)
			}
			if got := !strings.Contains(Plain(src), "]("); got != c.link {
				t.Errorf("Plain(%q) = %q has a link: %v, want %v", src, Plain(src), got, c.link)
			}
		})
	}
}
