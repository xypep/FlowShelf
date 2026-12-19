package markdown

import (
	"strings"
	"testing"
)

func TestRenderFormatsMarkdown(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"paragraph", "Hello *world* and **more**", "<p>Hello <em>world</em> and <strong>more</strong></p>"},
		{"line break", "one\ntwo", "<p>one<br>\ntwo</p>"},
		{"heading moves down", "# Title\n\n## Part", "<h3>Title</h3>\n<h4>Part</h4>"},
		{"deep heading is capped", "##### Five\n\n###### Six", "<h6>Five</h6>\n<h6>Six</h6>"},
		{"list", "- a\n- b", "<ul>\n<li>a</li>\n<li>b</li>\n</ul>"},
		{"numbered list keeps start", "3. c\n4. d", "<ol start=\"3\">\n<li>c</li>\n<li>d</li>\n</ol>"},
		{"code", "`x < y`", "<p><code>x &lt; y</code></p>"},
		{"code block", "```go\nfmt.Println(\"<hi>\")\n```", "<pre><code>fmt.Println(&#34;&lt;hi&gt;&#34;)\n</code></pre>"},
		{"strikethrough", "~~old~~", "<p><del>old</del></p>"},
		{"quote", "> said", "<blockquote>\n<p>said</p>\n</blockquote>"},
		{"link", "[site](https://example.com/a?b=1&c=2)", `<p><a href="https://example.com/a?b=1&amp;c=2" rel="nofollow noreferrer noopener" target="_blank">site</a></p>`},
		{"bare link", "see https://example.com now", `<p>see <a href="https://example.com" rel="nofollow noreferrer noopener" target="_blank">https://example.com</a> now</p>`},
		{"relative link stays in the tab", "[entry](/e/12)", `<p><a href="/e/12" rel="nofollow noreferrer">entry</a></p>`},
		{"table", "| a | b |\n|:--|--:|\n| 1 | 2 |", "<table>\n<thead>\n<tr>\n<th align=\"left\">a</th>\n<th align=\"right\">b</th>\n</tr>\n</thead>\n<tbody>\n<tr>\n<td align=\"left\">1</td>\n<td align=\"right\">2</td>\n</tr>\n</tbody>\n</table>"},
		{"empty", "", ""},
	}
	for _, c := range cases {
		if got := Render(c.in); got != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
	}
}

// attacks are texts that try to smuggle active content onto a page.
var attacks = []string{
	`<script>alert(1)</script>`,
	`<SCRIPT SRC=//evil.example/x.js></SCRIPT>`,
	"text <script>alert(1)</script> text",
	`<img src=x onerror=alert(1)>`,
	`<img src="https://evil.example/pixel.gif">`,
	`![tracker](https://evil.example/pixel.gif)`,
	`![x](javascript:alert(1))`,
	`<iframe src="https://evil.example"></iframe>`,
	`<object data="x"></object><embed src="x">`,
	`<svg onload=alert(1)><circle/></svg>`,
	`<math><mi xlink:href="javascript:alert(1)">x</mi></math>`,
	`<style>body{display:none}</style>`,
	`<link rel="stylesheet" href="https://evil.example/x.css">`,
	`<p style="position:fixed;inset:0">cover</p>`,
	`<div onclick="alert(1)" class="panel" id="main">x</div>`,
	`<a href="javascript:alert(1)">x</a>`,
	`[x](javascript:alert(1))`,
	`[x](JaVaScRiPt:alert(1))`,
	"[x](java\tscript:alert(1))",
	`[x](data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==)`,
	`[x](vbscript:msgbox(1))`,
	`[x](https://example.com "onmouseover=alert(1)")`,
	`[x](https://example.com/"onmouseover="alert(1))`,
	`<https://example.com/" onmouseover="alert(1)>`,
	`<form action="https://evil.example"><input name="password"><button>Sign in</button></form>`,
	`<meta http-equiv="refresh" content="0;url=https://evil.example">`,
	`<base href="https://evil.example/">`,
	`<video src="x" autoplay></video><audio src="x"></audio>`,
	"<details open ontoggle=alert(1)>x</details>",
	"```\n</code></pre><script>alert(1)</script>\n```",
	"<!-- comment --><script>alert(1)</script>",
	"<scr<script>ipt>alert(1)</scr</script>ipt>",
	`<a href="https://example.com" target="_top" style="color:red" onfocus=alert(1) autofocus>x</a>`,
	`<input autofocus onfocus=alert(1)>`,
	`<button formaction="javascript:alert(1)">x</button>`,
	"| a |\n|---|\n| <script>alert(1)</script> |",
}

// Markup that would do something. Escaped text such as "&lt;script" is fine.
var forbidden = []string{
	"<script", "<img", "<iframe", "<object", "<embed", "<svg", "<math", "<style", "<link",
	"<form", "<input", "<button", "<meta", "<base", "<video", "<audio", "<details", "<div",
	" style=", " class=", " id=", " src=", " onerror", " onload", " onclick", " onfocus",
	" onmouseover", " ontoggle", " autofocus", " formaction",
	"javascript:", "vbscript:", "data:text",
}

// Nothing a visitor types may end up as markup that the browser runs,
// loads or styles.
func TestRenderNeverEmitsActiveContent(t *testing.T) {
	for _, attack := range attacks {
		out := Render(attack)
		lower := strings.ToLower(out)
		for _, bad := range forbidden {
			// Inside escaped text ("&lt;a href=… onfocus=…") attribute names are harmless characters.
			if strings.Contains(stripEscapedText(lower), bad) {
				t.Errorf("Render(%q)\n  = %s\n  contains %q", attack, out, bad)
			}
		}
		for _, tag := range tagsIn(out) {
			if !allowedTags[tag] {
				t.Errorf("Render(%q)\n  = %s\n  contains the element <%s>", attack, out, tag)
			}
		}
	}
}

var allowedTags = map[string]bool{
	"p": true, "br": true, "hr": true, "strong": true, "em": true, "del": true, "code": true, "pre": true,
	"blockquote": true, "ul": true, "ol": true, "li": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"table": true, "thead": true, "tbody": true, "tr": true, "th": true, "td": true, "a": true,
}

// tagsIn lists the names of all elements that really are markup in html.
func tagsIn(html string) []string {
	var tags []string
	for i := 0; i < len(html); i++ {
		if html[i] != '<' {
			continue
		}
		j := i + 1
		if j < len(html) && html[j] == '/' {
			j++
		}
		start := j
		for j < len(html) && (html[j] >= 'a' && html[j] <= 'z' || html[j] >= 'A' && html[j] <= 'Z' || html[j] >= '0' && html[j] <= '9') {
			j++
		}
		tags = append(tags, strings.ToLower(html[start:j]))
	}
	return tags
}

// stripEscapedText removes everything outside of tags, leaving only the
// markup itself ("<a href=…>") for attribute checks.
func stripEscapedText(html string) string {
	var b strings.Builder
	inTag := false
	for _, r := range html {
		switch {
		case r == '<':
			inTag = true
			b.WriteRune(r)
		case r == '>':
			inTag = false
			b.WriteRune(r)
		case inTag:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func TestRenderShowsTypedHTMLAsText(t *testing.T) {
	got := Render("Use <b>bold</b> or List<T> here")
	if !strings.Contains(got, "&lt;b&gt;bold&lt;/b&gt;") || !strings.Contains(got, "List&lt;T&gt;") {
		t.Errorf("typed HTML is not shown as text: %s", got)
	}
	got = Render("<div>\nblock\n</div>")
	if !strings.Contains(got, "&lt;div&gt;") || strings.Contains(got, "<div") {
		t.Errorf("HTML block is not shown as text: %s", got)
	}
}

func TestRenderTurnsImagesIntoLinks(t *testing.T) {
	got := Render("![a screenshot](https://example.com/shot.png)")
	want := `<p><a href="https://example.com/shot.png" rel="nofollow noreferrer noopener" target="_blank">a screenshot</a></p>`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := Render("![](https://example.com/shot.png)"); !strings.Contains(got, ">https://example.com/shot.png</a>") {
		t.Errorf("image without text has no visible link: %s", got)
	}
}

func TestTextAndExcerpt(t *testing.T) {
	src := "# Main *Bus*\n\nA 4-lane [main bus](https://example.com) feeding\ncircuits.\n\n- one\n- two\n\n```\ncode line\n```\n<b>x</b>"
	if got, want := Text(src), "Main Bus A 4-lane main bus feeding circuits. one two code line"; !strings.HasPrefix(got, want) {
		t.Errorf("Text = %q, want prefix %q", got, want)
	}
	if strings.ContainsAny(Text(src), "#*[]()`") {
		t.Errorf("Text keeps markup: %q", Text(src))
	}
	// An excerpt is running text: no heading, list, table or code.
	long := "# Iron farm\n\nProduces **9,000 ingots** per hour.\nNeeds:\n\n- 3 villagers\n\n| Level | Rate |\n|---|--:|\n| 1 | 300 |\n\n```\n/give @p iron\n```\n\n> Tested on 1.21. See [the wiki](https://example.com/wiki).\n\nUse <b>care</b> and `tnt`."
	if got, want := Excerpt(long, 200), "Produces 9,000 ingots per hour. Needs: Tested on 1.21. See the wiki. Use care and tnt."; got != want {
		t.Errorf("Excerpt = %q\n want     %q", got, want)
	}
	// Without any paragraph, whatever can be read is better than nothing.
	if got := Excerpt("# Only a heading\n\n- one\n- two", 50); got != "Only a heading one two" {
		t.Errorf("Excerpt without paragraphs = %q", got)
	}
	if got := Excerpt("", 50); got != "" {
		t.Errorf("Excerpt of nothing = %q", got)
	}
	if got := Excerpt("short text", 50); got != "short text" {
		t.Errorf("Excerpt = %q", got)
	}
	if got := Excerpt("The quick brown fox jumps over the lazy dog", 20); got != "The quick brown fox…" {
		t.Errorf("Excerpt = %q", got)
	}
	if got := Excerpt("äöüäöüäöüäöüäöüäöü", 5); got != "äöüäö…" {
		t.Errorf("Excerpt of umlauts = %q", got)
	}
}
