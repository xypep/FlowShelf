// Package smartimport reads pasted text – a forum post, a readme, the text
// of a web page – and suggests what belongs in which field of the entry
// form. It only suggests: the result fills an editable form and nothing
// is stored before the member saves it.
//
// The parser knows English and German labels ("Author:", "Autor:"), the
// labels of the category's own fields, Markdown headings, hashtags, links
// and common license names. Whatever it does not recognise ends up in the
// description, so nothing pasted gets lost.
package smartimport

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxText is the most text one import reads, in bytes.
const MaxText = 64 << 10

// Targets of the entry itself. Category fields are named by their Key.
const (
	Title       = "title"
	Description = "description"
	Tags        = "tags"
	Author      = "original_author"
	Source      = "source_url"
	License     = "license"
	Videos      = "videos"
	Version     = "version"
)

// Kinds of category fields, as in the store.
const (
	KindText        = "text"
	KindNumber      = "number"
	KindSelect      = "select"
	KindMultiSelect = "multiselect"
	KindBool        = "bool"
	KindDimensions  = "dimensions"
)

// Field is a field of the chosen category.
type Field struct {
	Key     string // the target name, e.g. the form control "f12"
	Label   string
	Kind    string
	Unit    string
	Options []string // labels of the options of a select field
}

// Mark is a part of the text that was taken into a field: Text[Start:End].
type Mark struct {
	Start, End int
	Target     string
}

// Result holds the suggestions.
type Result struct {
	// Values maps a target to its suggestion: one string for most, the
	// option labels of a multi-select, three numbers for dimensions.
	Values map[string][]string
	// Description is the text that no field took.
	Description string
	// Marks are the recognised parts, in order and without overlaps.
	Marks []Mark
}

// Value returns the first suggestion for a target.
func (r Result) Value(target string) string {
	if v := r.Values[target]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// aliases are the labels the parser understands for the parts of an entry,
// normalised (see normal).
var aliases = map[string]string{
	"title": Title, "titel": Title, "name": Title, "project": Title, "projekt": Title,
	"description": Description, "beschreibung": Description, "about": Description, "summary": Description,
	"zusammenfassung": Description, "info": Description,
	"tags": Tags, "tag": Tags, "keywords": Tags, "labels": Tags, "schlagwörter": Tags, "schlagworte": Tags,
	"stichwörter": Tags, "stichworte": Tags,
	"author": Author, "autor": Author, "autorin": Author, "original author": Author, "creator": Author,
	"ersteller": Author, "erstellerin": Author, "erstellt von": Author, "made by": Author, "by": Author,
	"von": Author, "urheber": Author, "urheberin": Author, "designer": Author, "builder": Author,
	"source": Source, "quelle": Source, "url": Source, "link": Source, "website": Source, "webseite": Source,
	"homepage": Source, "original": Source, "download": Source,
	"license": License, "licence": License, "lizenz": License,
	"version": Version, "release": Version,
	"video": Videos, "videos": Videos, "youtube": Videos, "showcase": Videos,
}

var (
	headingLine = regexp.MustCompile(`^#{1,6}\s+(.+?)\s*#*\s*$`)
	// keyValue is "Label: value" at the start of a line. The label is
	// short; "https://…" is not a label because its value starts with "//".
	// Bold labels work too: "**Author:** Mia", "**Author**: Mia".
	keyValue    = regexp.MustCompile(`^(?:\*\*|__)?([\p{L}][\p{L}\p{N} ()/.'’_-]{0,40}?)\s*(?:\*\*|__)?\s*[:=：]\s*(?:\*\*|__)?\s*(.+?)(?:\*\*|__)?$`)
	byLine      = regexp.MustCompile(`(?i)^(?:made by|created by|built by|erstellt von|gebaut von|by|von)\s+(.{1,60})$`)
	urlPattern  = regexp.MustCompile(`https?://[^\s<>"'()\[\]{}]+`)
	hashtag     = regexp.MustCompile(`(?:^|[\s(,;])#(\p{L}[\p{L}\p{N}_-]{0,49})`)
	numberIn    = regexp.MustCompile(`-?\d+(?:[.,]\d+)?`)
	versionIn   = regexp.MustCompile(`\d+\.\d+(?:\.\d+)*`)
	dimensionIn = regexp.MustCompile(`(\d+(?:[.,]\d+)?)\s*[x×*]\s*(\d+(?:[.,]\d+)?)(?:\s*[x×*]\s*(\d+(?:[.,]\d+)?))?`)
	bullet      = regexp.MustCompile(`^(?:[-*•+]\s+|\d+[.)]\s+)`)
)

// licenses are the license names the parser finds anywhere in the text,
// most specific first. Short upper-case names must match in capitals:
// "mit" is a German word.
var licenses = []struct {
	pattern *regexp.Regexp
	name    string
}{
	{regexp.MustCompile(`(?i)\bCC[ -]BY[ -]NC[ -]SA(?:[ -](\d\.\d))?\b`), "CC BY-NC-SA"},
	{regexp.MustCompile(`(?i)\bCC[ -]BY[ -]NC(?:[ -](\d\.\d))?\b`), "CC BY-NC"},
	{regexp.MustCompile(`(?i)\bCC[ -]BY[ -]SA(?:[ -](\d\.\d))?\b`), "CC BY-SA"},
	{regexp.MustCompile(`(?i)\bCC[ -]BY(?:[ -](\d\.\d))?\b`), "CC BY"},
	{regexp.MustCompile(`(?i)\bCC0(?:[ -](1\.0))?\b`), "CC0"},
	{regexp.MustCompile(`\bMIT(?: [Ll]icen[sc]e| [Ll]izenz)?\b`), "MIT"},
	{regexp.MustCompile(`\bGPL[ -]?v?3(?:\.0)?\b`), "GPL-3.0"},
	{regexp.MustCompile(`\bApache(?: [Ll]icen[sc]e)?[ -]2(?:\.0)?\b`), "Apache-2.0"},
	{regexp.MustCompile(`(?i)\b(?:all rights reserved|alle rechte vorbehalten)\b`), "All rights reserved"},
	{regexp.MustCompile(`(?i)\b(?:public domain|gemeinfrei)\b`), "Public domain"},
}

// parser carries the state of one Parse.
type parser struct {
	text   string
	fields []Field
	res    Result
	// kept are the lines of the description, with their offsets.
	kept []line
	// inline finds "Label: value" of each field inside a sentence;
	// compiled once per parse, not once per line.
	inline []*regexp.Regexp
}

type line struct {
	start int
	text  string
}

// Parse suggests field values for text. fields are the fields of the
// chosen category; they may be empty.
func Parse(text string, fields []Field) Result {
	text = Normalize(text)
	p := &parser{text: text, fields: fields, res: Result{Values: map[string][]string{}}}
	for _, f := range fields {
		p.inline = append(p.inline, inlineLabel(f.Label))
	}
	lines := splitLines(text)
	p.findTitle(lines)
	for _, l := range lines {
		if !p.takeLine(l) {
			p.kept = append(p.kept, l)
		}
	}
	p.scanInline()
	p.res.Description = p.description()
	p.res.Marks = tidy(p.res.Marks)
	return p.res
}

// Normalize gives text the form Parse works on and marks refer to: Unix
// line ends, valid UTF-8, at most MaxText bytes.
func Normalize(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.ToValidUTF8(text, "")
	if len(text) > MaxText {
		cut := MaxText
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	return text
}

func splitLines(text string) []line {
	var lines []line
	start := 0
	for i := 0; i <= len(text); i++ {
		if i == len(text) || text[i] == '\n' {
			lines = append(lines, line{start: start, text: text[start:i]})
			start = i + 1
		}
	}
	return lines
}

// findTitle takes the first Markdown heading as the title, or else a
// short first line that reads like one.
func (p *parser) findTitle(lines []line) {
	for _, l := range lines {
		if m := headingLine.FindStringSubmatchIndex(l.text); m != nil {
			p.set(Title, l.start+m[2], l.start+m[3])
			return
		}
	}
	var first *line
	nonEmpty := 0
	for i := range lines {
		if strings.TrimSpace(lines[i].text) == "" {
			continue
		}
		nonEmpty++
		if first == nil {
			first = &lines[i]
		}
	}
	if first == nil || nonEmpty < 2 {
		return
	}
	s := strings.TrimSpace(first.text)
	if utf8.RuneCountInString(s) > 100 || strings.HasSuffix(s, ".") || strings.HasSuffix(s, ":") ||
		urlPattern.MatchString(s) || byLine.MatchString(s) || strings.HasPrefix(s, "#") {
		return
	}
	if m := keyValue.FindStringSubmatch(s); m != nil && !strings.HasPrefix(m[2], "//") {
		return
	}
	start := first.start + strings.Index(first.text, s)
	p.set(Title, start, start+len(s))
}

// takeLine handles a line that is a part of its own: the title line, a
// "Label: value" line, "by …", a lone link, a row of hashtags. It reports
// whether the line was used up and so stays out of the description.
func (p *parser) takeLine(l line) bool {
	if p.isTitleLine(l) {
		return true
	}
	content, offset := trimLine(l)
	if content == "" {
		return false
	}
	if m := keyValue.FindStringSubmatchIndex(content); m != nil {
		key, value := content[m[2]:m[3]], content[m[4]:m[5]]
		if !strings.HasPrefix(value, "//") {
			if target, field := p.targetOf(key); target != "" {
				if target == Description {
					// The label goes, the text stays.
					p.kept = append(p.kept, line{start: offset + m[4], text: value})
					return true
				}
				return p.assign(target, field, offset+m[4], offset+m[5])
			}
		}
	}
	if m := byLine.FindStringSubmatchIndex(content); m != nil && !p.has(Author) {
		p.set(Author, offset+m[2], offset+m[3])
		return true
	}
	if loc := urlPattern.FindStringIndex(content); loc != nil && loc[0] == 0 && strings.TrimRight(content[loc[1]:], ".,;:!? ") == "" {
		p.takeURL(offset+loc[0], offset+trimURL(content[loc[0]:loc[1]], loc[0]))
		return true
	}
	if onlyHashtags(content) {
		for _, m := range hashtag.FindAllStringSubmatchIndex(content, -1) {
			p.addTag(offset+m[2], offset+m[3])
		}
		return true
	}
	return false
}

func (p *parser) isTitleLine(l line) bool {
	start, end := p.span(Title)
	return start >= l.start && end <= l.start+len(l.text) && end > start
}

// trimLine drops leading space and a list bullet; offset is where the
// rest starts in the text.
func trimLine(l line) (string, int) {
	s := strings.TrimLeftFunc(l.text, unicode.IsSpace)
	offset := l.start + len(l.text) - len(s)
	if m := bullet.FindString(s); m != "" {
		s, offset = s[len(m):], offset+len(m)
	}
	return strings.TrimRightFunc(s, unicode.IsSpace), offset
}

func onlyHashtags(s string) bool {
	if !strings.HasPrefix(s, "#") {
		return false
	}
	rest := hashtag.ReplaceAllString(" "+s, "")
	return strings.TrimFunc(rest, func(r rune) bool { return unicode.IsSpace(r) || r == ',' || r == ';' }) == ""
}

// targetOf finds what a label stands for: a field of the category first,
// then a part of the entry.
func (p *parser) targetOf(key string) (string, *Field) {
	n := normal(key)
	for i := range p.fields {
		f := &p.fields[i]
		if n == normal(f.Label) || (f.Unit != "" && n == normal(f.Label+" ("+f.Unit+")")) {
			return f.Key, f
		}
	}
	return aliases[n], nil
}

// normal lowercases a label and drops what varies between ways of writing
// it: a trailing unit in brackets, extra spaces, quotes.
func normal(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Trim(s, `"'“”„*_`)
	return strings.Join(strings.Fields(s), " ")
}

// assign reads Text[start:end] as a value of target. It reports whether
// the value fitted; a value that does not fit stays in the description.
func (p *parser) assign(target string, field *Field, start, end int) bool {
	raw := p.text[start:end]
	switch {
	case target == Tags:
		p.addTags(start, end)
		return true
	case target == Videos || target == Source:
		loc := urlPattern.FindStringIndex(raw)
		if loc == nil {
			return false
		}
		p.takeURLAs(target, start+loc[0], start+trimURL(raw[loc[0]:loc[1]], loc[0]))
		return true
	case target == License:
		if p.has(License) {
			return false
		}
		value := strings.TrimSpace(strings.TrimRight(raw, "."))
		if name := licenseIn(value); name != "" {
			value = name
		}
		p.setValue(License, start, end, value)
		return true
	case field != nil:
		return p.assignField(*field, start, end)
	}
	if p.has(target) {
		return false
	}
	p.set(target, start, end)
	return true
}

// assignField reads a value for a category field.
func (p *parser) assignField(f Field, start, end int) bool {
	if p.has(f.Key) {
		return false
	}
	raw := p.text[start:end]
	switch f.Kind {
	case KindNumber:
		loc := numberIn.FindStringIndex(raw)
		if loc == nil {
			return false
		}
		p.setValue(f.Key, start+loc[0], start+loc[1], strings.Replace(raw[loc[0]:loc[1]], ",", ".", 1))
	case KindBool:
		value := yesNo(raw)
		if value == "" {
			return false
		}
		p.setValue(f.Key, start, end, value)
	case KindSelect:
		option := optionIn(f.Options, raw)
		if option == "" {
			return false
		}
		p.setValue(f.Key, start, end, option)
	case KindMultiSelect:
		var chosen []string
		for _, part := range splitList(raw) {
			if option := optionIn(f.Options, part); option != "" && !contains(chosen, option) {
				chosen = append(chosen, option)
			}
		}
		if len(chosen) == 0 {
			return false
		}
		p.res.Values[f.Key] = chosen
		p.mark(f.Key, start, end)
	case KindDimensions:
		m := dimensionIn.FindStringSubmatchIndex(raw)
		if m == nil {
			return false
		}
		var values []string
		for i := 1; i <= 3; i++ {
			if m[2*i] >= 0 {
				values = append(values, strings.Replace(raw[m[2*i]:m[2*i+1]], ",", ".", 1))
			}
		}
		p.res.Values[f.Key] = values
		p.mark(f.Key, start+m[0], start+m[1])
	default:
		value := strings.TrimSpace(raw)
		if value == "" {
			return false
		}
		p.set(f.Key, start, end)
	}
	return true
}

// scanInline looks through the lines of the description for parts that
// belong in a field but sit inside a sentence: "Throughput: 40/s",
// "40/s", "Tested on 2.0.28", links, hashtags, license names. These stay
// in the description as well; the field gets a copy.
func (p *parser) scanInline() {
	for _, l := range p.kept {
		for i, f := range p.fields {
			if p.has(f.Key) {
				continue
			}
			if m := p.inline[i].FindStringSubmatchIndex(l.text); m != nil {
				p.assignField(f, l.start+m[2], l.start+m[3])
			}
		}
	}
	for _, f := range p.fields {
		if p.has(f.Key) {
			continue
		}
		switch {
		case f.Kind == KindNumber && f.Unit != "":
			p.findWithUnit(f)
		case f.Kind == KindText && strings.Contains(strings.ToLower(f.Label), "version"):
			p.findFirst(f.Key, versionIn)
		}
	}
	for _, l := range p.kept {
		for _, loc := range urlPattern.FindAllStringIndex(l.text, -1) {
			p.takeURL(l.start+loc[0], l.start+trimURL(l.text[loc[0]:loc[1]], loc[0]))
		}
		for _, m := range hashtag.FindAllStringSubmatchIndex(l.text, -1) {
			p.addTag(l.start+m[2], l.start+m[3])
		}
		if !p.has(License) {
			for _, license := range licenses {
				if loc := license.pattern.FindStringSubmatchIndex(l.text); loc != nil {
					p.setValue(License, l.start+loc[0], l.start+loc[1], licenseName(license.name, l.text, loc))
					break
				}
			}
		}
	}
}

// inlineLabel finds "Label: value" inside a sentence. The value runs to
// the next comma, semicolon or full stop that ends a sentence.
func inlineLabel(label string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])` + regexp.QuoteMeta(strings.TrimSpace(label)) +
		`(?:\s*\([^)]*\))?\s*[:=]\s*(.+?)(?:[,;]|\.(?:\s|$)|$)`)
}

// findWithUnit finds a number followed by the unit of the field: "40/s",
// "120 blocks". It must be the only such number, or it is left alone.
func (p *parser) findWithUnit(f Field) {
	pattern := regexp.MustCompile(`(-?\d+(?:[.,]\d+)?)\s*` + regexp.QuoteMeta(f.Unit))
	var found [][]int
	for _, l := range p.kept {
		for _, m := range pattern.FindAllStringSubmatchIndex(l.text, -1) {
			end := m[1]
			if end < len(l.text) {
				if r, _ := utf8.DecodeRuneInString(l.text[end:]); unicode.IsLetter(r) || unicode.IsDigit(r) {
					continue
				}
			}
			found = append(found, []int{l.start + m[2], l.start + m[3]})
		}
	}
	if len(found) == 1 {
		start, end := found[0][0], found[0][1]
		p.setValue(f.Key, start, end, strings.Replace(p.text[start:end], ",", ".", 1))
	}
}

// findFirst takes the first match of pattern in the description that is
// not part of a link.
func (p *parser) findFirst(target string, pattern *regexp.Regexp) {
	for _, l := range p.kept {
		links := urlPattern.FindAllStringIndex(l.text, -1)
		for _, loc := range pattern.FindAllStringIndex(l.text, -1) {
			if inside(loc, links) || !standsAlone(l.text, loc) {
				continue
			}
			p.set(target, l.start+loc[0], l.start+loc[1])
			return
		}
	}
}

func inside(loc []int, spans [][]int) bool {
	for _, s := range spans {
		if loc[0] >= s[0] && loc[1] <= s[1] {
			return true
		}
	}
	return false
}

// standsAlone reports whether text[loc] is not glued to letters or digits.
func standsAlone(text string, loc []int) bool {
	if loc[0] > 0 {
		if r, _ := utf8.DecodeLastRuneInString(text[:loc[0]]); unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	if loc[1] < len(text) {
		if r, _ := utf8.DecodeRuneInString(text[loc[1]:]); unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// takeURL files a link: YouTube links are videos, the first other link
// is the source.
func (p *parser) takeURL(start, end int) {
	if isYouTube(p.text[start:end]) {
		p.takeURLAs(Videos, start, end)
		return
	}
	p.takeURLAs(Source, start, end)
}

func (p *parser) takeURLAs(target string, start, end int) {
	link := p.text[start:end]
	if target == Videos || isYouTube(link) {
		if !contains(p.res.Values[Videos], link) {
			p.res.Values[Videos] = append(p.res.Values[Videos], link)
			p.mark(Videos, start, end)
		}
		return
	}
	if !p.has(Source) {
		p.set(Source, start, end)
	}
}

func isYouTube(link string) bool {
	host := strings.ToLower(link)
	host = strings.TrimPrefix(strings.TrimPrefix(host, "https://"), "http://")
	host = strings.TrimPrefix(strings.TrimPrefix(host, "www."), "m.")
	return strings.HasPrefix(host, "youtube.com/") || strings.HasPrefix(host, "youtu.be/")
}

// trimURL drops punctuation that ends the sentence around a link; it
// returns the end of the link relative to the line.
func trimURL(link string, start int) int {
	return start + len(strings.TrimRight(link, ".,;:!?"))
}

// addTags splits a list of tags: by commas or semicolons, or by spaces
// when there are none.
func (p *parser) addTags(start, end int) {
	raw := p.text[start:end]
	separators := ",;"
	if !strings.ContainsAny(raw, separators) {
		separators = " \t"
	}
	offset := 0
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return strings.ContainsRune(separators, r) }) {
		from := strings.Index(raw[offset:], part) + offset
		offset = from + len(part)
		tag := strings.TrimSpace(part)
		from += strings.Index(part, tag)
		if strings.HasPrefix(tag, "#") {
			tag, from = tag[1:], from+1
		}
		tag = strings.TrimRight(tag, ".")
		if tag != "" {
			p.addTagValue(tag, start+from, start+from+len(tag))
		}
	}
}

func (p *parser) addTag(start, end int) { p.addTagValue(p.text[start:end], start, end) }

func (p *parser) addTagValue(tag string, start, end int) {
	for _, have := range p.res.Values[Tags] {
		if strings.EqualFold(have, tag) {
			return
		}
	}
	p.res.Values[Tags] = append(p.res.Values[Tags], tag)
	p.mark(Tags, start, end)
}

func (p *parser) has(target string) bool { return len(p.res.Values[target]) > 0 }

// set takes Text[start:end], trimmed, as the value of target.
func (p *parser) set(target string, start, end int) {
	raw := p.text[start:end]
	value := strings.TrimSpace(raw)
	start += strings.Index(raw, value)
	p.setValue(target, start, start+len(value), value)
}

func (p *parser) setValue(target string, start, end int, value string) {
	p.res.Values[target] = []string{value}
	p.mark(target, start, end)
}

func (p *parser) mark(target string, start, end int) {
	if end > start {
		p.res.Marks = append(p.res.Marks, Mark{Start: start, End: end, Target: target})
	}
}

// span returns where the value of target was found; 0, 0 if nowhere.
func (p *parser) span(target string) (int, int) {
	for _, m := range p.res.Marks {
		if m.Target == target {
			return m.Start, m.End
		}
	}
	return 0, 0
}

// description joins the lines no field used up, keeping paragraphs.
func (p *parser) description() string {
	var b strings.Builder
	blank := 0
	for _, l := range p.kept {
		s := strings.TrimRightFunc(l.text, unicode.IsSpace)
		if strings.TrimSpace(s) == "" {
			blank++
			continue
		}
		if b.Len() > 0 {
			if blank > 0 {
				b.WriteString("\n\n")
			} else {
				b.WriteString("\n")
			}
		}
		blank = 0
		b.WriteString(s)
	}
	return b.String()
}

// tidy sorts marks and drops those that overlap an earlier one.
func tidy(marks []Mark) []Mark {
	sort.SliceStable(marks, func(i, j int) bool { return marks[i].Start < marks[j].Start })
	out := marks[:0]
	end := -1
	for _, m := range marks {
		if m.Start < end {
			continue
		}
		out = append(out, m)
		end = m.End
	}
	return out
}

// yesNo reads a yes/no answer in English or German.
func yesNo(raw string) string {
	switch normal(strings.TrimRight(raw, ".!")) {
	case "yes", "y", "ja", "j", "true", "1", "x", "✓", "✔", "required", "erforderlich", "benötigt", "needed", "on":
		return "yes"
	case "no", "n", "nein", "false", "0", "-", "–", "not required", "nicht erforderlich", "none", "keine", "off":
		return "no"
	}
	return ""
}

// optionIn finds the option a value names: the same words, or the value
// containing the option as a word.
func optionIn(options []string, raw string) string {
	value := normal(strings.TrimRight(raw, "."))
	for _, option := range options {
		if normal(option) == value {
			return option
		}
	}
	for _, option := range options {
		o := normal(option)
		if o == "" {
			continue
		}
		if i := strings.Index(value, o); i >= 0 && standsAlone(value, []int{i, i + len(o)}) {
			return option
		}
	}
	return ""
}

var listSeparator = regexp.MustCompile(`\s*(?:[,;/]|\band\b|\bund\b)\s*`)

func splitList(raw string) []string { return listSeparator.Split(raw, -1) }

// licenseIn names the license a value mentions, or "".
func licenseIn(value string) string {
	for _, license := range licenses {
		if loc := license.pattern.FindStringSubmatchIndex(value); loc != nil {
			return licenseName(license.name, value, loc)
		}
	}
	return ""
}

// licenseName completes a Creative Commons name with its version, as the
// form suggests it ("CC BY-SA 4.0").
func licenseName(name, text string, loc []int) string {
	if !strings.HasPrefix(name, "CC") {
		return name
	}
	version := ""
	if len(loc) >= 4 && loc[2] >= 0 {
		version = text[loc[2]:loc[3]]
	}
	switch {
	case version != "":
		return name + " " + version
	case name == "CC0":
		return "CC0 1.0"
	}
	return name + " 4.0"
}

func contains(list []string, s string) bool {
	for _, have := range list {
		if have == s {
			return true
		}
	}
	return false
}
