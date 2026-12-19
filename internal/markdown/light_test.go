package markdown

import (
	"strings"
	"testing"
)

func TestRenderLightFormatsWhatARemarkNeeds(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"paragraph", "Works *well*, **thanks**", "<p>Works <em>well</em>, <strong>thanks</strong></p>"},
		{"paragraphs", "one\n\ntwo", "<p>one</p>\n<p>two</p>"},
		{"line break", "one\ntwo", "<p>one<br>\ntwo</p>"},
		{"strikethrough", "~~old~~", "<p><del>old</del></p>"},
		{"code", "`x < y`", "<p><code>x &lt; y</code></p>"},
		{"code block", "```\n<b>\n```", "<pre><code>&lt;b&gt;\n</code></pre>"},
		{"indented code", "    x := 1", "<pre><code>x := 1\n</code></pre>"},
		{"quote", "> said", "<blockquote>\n<p>said</p>\n</blockquote>"},
		{"list", "- a\n- b", "<ul>\n<li>a</li>\n<li>b</li>\n</ul>"},
		{"numbered list", "1. a\n2. b", "<ol>\n<li>a</li>\n<li>b</li>\n</ol>"},
		{"link", "[site](https://example.com)", `<p><a href="https://example.com" rel="nofollow noreferrer noopener" target="_blank">site</a></p>`},
		{"bare link", "see https://example.com", `<p>see <a href="https://example.com" rel="nofollow noreferrer noopener" target="_blank">https://example.com</a></p>`},
		{"link to an entry", "[this one](/e/12)", `<p><a href="/e/12" rel="nofollow noreferrer">this one</a></p>`},
		{"empty", "", ""},
	}
	for _, c := range cases {
		if got := RenderLight(c.in); got != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
	}
}

// What belongs to a document rather than a remark is shown as typed.
func TestRenderLightLeavesTheRestAsText(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"heading", "# 1 is the best", "<p># 1 is the best</p>"},
		{"underlined heading", "Title\n===", "<p>Title<br>\n===</p>"},
		{"rule", "above\n\n---\n\nbelow", "<p>above</p>\n<p>---</p>\n<p>below</p>"},
		{"table", "| a | b |\n|---|---|\n| 1 | 2 |", "<p>| a | b |<br>\n|---|---|<br>\n| 1 | 2 |</p>"},
		{"typed HTML", "Use <b>bold</b> or List<T>", "<p>Use &lt;b&gt;bold&lt;/b&gt; or List&lt;T&gt;</p>"},
		{"HTML block", "<div>\nblock\n</div>", "<p>&lt;div&gt;<br>\nblock<br>\n&lt;/div&gt;</p>"},
		{"picture becomes a link", "![shot](https://example.com/s.png)", `<p><a href="https://example.com/s.png" rel="nofollow noreferrer noopener" target="_blank">shot</a></p>`},
	}
	for _, c := range cases {
		if got := RenderLight(c.in); got != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
	}
}

var lightTags = map[string]bool{
	"p": true, "br": true, "strong": true, "em": true, "del": true, "code": true, "pre": true,
	"blockquote": true, "ul": true, "ol": true, "li": true, "a": true,
}

// A comment is typed by anyone with an account: it gets the same attacks
// as a description and must come out as harmless.
func TestRenderLightNeverEmitsActiveContent(t *testing.T) {
	texts := append([]string{
		"# <script>alert(1)</script>",
		"- <img src=x onerror=alert(1)>",
		"> [x](javascript:alert(1))",
		"~~<svg onload=alert(1)>~~",
	}, attacks...)
	for _, attack := range texts {
		out := RenderLight(attack)
		markup := stripEscapedText(strings.ToLower(out))
		for _, bad := range forbidden {
			if strings.Contains(markup, bad) {
				t.Errorf("RenderLight(%q)\n  = %s\n  contains %q", attack, out, bad)
			}
		}
		for _, tag := range tagsIn(out) {
			if !lightTags[tag] {
				t.Errorf("RenderLight(%q)\n  = %s\n  contains the element <%s>", attack, out, tag)
			}
		}
	}
}

// Whatever is typed is shown: no construct makes words disappear.
func TestRenderLightLosesNoWords(t *testing.T) {
	texts := []string{
		"plain words",
		"    deeply indented words",
		"\tafter a tab",
		"- item\n\n        far inside",
		"# heading words\n\n## more",
		"Title\n---\nbody",
		"[label]: https://example.com\n\nuses [label] here",
		"| cell one | cell two |\n|---|---|",
		"<div>inside a block</div>",
		"<!-- remark -->visible",
		"***\n___\nrule words",
	}
	for _, text := range texts {
		out := RenderLight(text)
		for _, word := range strings.Fields(text) {
			word = strings.Trim(word, "#|-*_[]:<>!/")
			if len(word) < 4 || strings.Contains(word, "<") || strings.Contains(word, ">") {
				continue
			}
			if !strings.Contains(out, word) {
				t.Errorf("RenderLight(%q) = %q: %q is gone", text, out, word)
			}
		}
	}
}
