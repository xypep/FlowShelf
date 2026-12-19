package urlimport

import (
	"encoding/json"
	"io"
	"net/url"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// skipped are elements whose text is not part of what the page says.
var skipped = map[atom.Atom]bool{
	atom.Script: true, atom.Style: true, atom.Noscript: true, atom.Template: true, atom.Svg: true,
	atom.Nav: true, atom.Header: true, atom.Footer: true, atom.Aside: true, atom.Form: true,
	atom.Button: true, atom.Select: true, atom.Iframe: true, atom.Head: true,
}

// blocks end a line of text.
var blocks = map[atom.Atom]bool{
	atom.P: true, atom.Div: true, atom.Br: true, atom.Li: true, atom.Ul: true, atom.Ol: true,
	atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
	atom.Tr: true, atom.Table: true, atom.Section: true, atom.Article: true, atom.Pre: true,
	atom.Blockquote: true, atom.Dt: true, atom.Dd: true, atom.Hr: true, atom.Main: true,
}

// found collects the values of one source of metadata.
type found struct {
	title, description, author, site, license, link string
	keywords                                        []string
}

// Parse reads a page. base is its address, for relative links.
func Parse(r io.Reader, base *url.URL) (Page, error) {
	doc, err := html.Parse(r)
	if err != nil {
		return Page{}, err
	}
	var ld, og, meta found
	var titleTag, canonical string
	var article, main, body *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.DataAtom {
			case atom.Title:
				if titleTag == "" {
					titleTag = textOf(n)
				}
			case atom.Meta:
				readMeta(n, &og, &meta)
			case atom.Link:
				rel := strings.ToLower(attr(n, "rel"))
				if hasWord(rel, "canonical") && canonical == "" {
					canonical = attr(n, "href")
				}
				if hasWord(rel, "license") && meta.license == "" {
					meta.license = attr(n, "href")
				}
			case atom.Script:
				if strings.EqualFold(strings.TrimSpace(attr(n, "type")), "application/ld+json") {
					readLinkedData(textOf(n), &ld)
				}
			case atom.Article:
				if article == nil {
					article = n
				}
			case atom.Main:
				if main == nil {
					main = n
				}
			case atom.Body:
				body = n
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	page := Page{
		Title:       first(ld.title, og.title, meta.title, titleTag),
		Description: first(ld.description, og.description, meta.description),
		Author:      first(ld.author, meta.author, og.author),
		SiteName:    first(og.site, ld.site),
		License:     first(ld.license, meta.license),
		Keywords:    ld.keywords,
	}
	if len(page.Keywords) == 0 {
		page.Keywords = meta.keywords
	}
	page.URL = base.String()
	for _, candidate := range []string{canonical, og.link, ld.link} {
		if u := absolute(base, candidate); u != "" {
			page.URL = u
			break
		}
	}
	if u := absolute(base, page.License); u != "" {
		page.License = licenseOf(u)
	}
	switch {
	case article != nil:
		page.Text = readable(article)
	case main != nil:
		page.Text = readable(main)
	case body != nil:
		page.Text = readable(body)
	}
	return page, nil
}

// readMeta reads one <meta> element.
func readMeta(n *html.Node, og, meta *found) {
	content := clean(attr(n, "content"))
	if content == "" {
		return
	}
	switch strings.ToLower(attr(n, "property")) {
	case "og:title":
		og.title = content
	case "og:description":
		og.description = content
	case "og:site_name":
		og.site = content
	case "og:url":
		og.link = content
	case "article:author", "book:author":
		// Often a profile address; a name is kept, an address is not.
		if !strings.Contains(content, "://") {
			og.author = content
		}
	}
	switch strings.ToLower(attr(n, "name")) {
	case "description":
		meta.description = content
	case "author", "dc.creator", "dcterms.creator":
		meta.author = content
	case "twitter:title":
		meta.title = content
	case "twitter:description":
		if meta.description == "" {
			meta.description = content
		}
	case "keywords":
		meta.keywords = splitKeywords(content)
	case "license", "dc.rights", "dcterms.license":
		meta.license = content
	}
}

// readLinkedData reads schema.org data from JSON-LD: the first item that
// describes a work (not the site, an organisation or a breadcrumb list).
func readLinkedData(raw string, into *found) {
	var data any
	if json.Unmarshal([]byte(raw), &data) != nil {
		return
	}
	for _, item := range items(data) {
		types := strings.ToLower(strings.Join(stringsOf(item["@type"]), " "))
		if types == "" || strings.Contains(types, "breadcrumb") || strings.Contains(types, "organization") ||
			types == "person" || types == "imageobject" || types == "searchaction" {
			continue
		}
		if types == "website" {
			if into.site == "" {
				into.site = clean(str(item["name"]))
			}
			continue
		}
		if into.title != "" {
			continue
		}
		// Sites often write HTML entities into JSON-LD ("&amp;").
		into.title = clean(html.UnescapeString(first(str(item["headline"]), str(item["name"]))))
		into.description = clean(html.UnescapeString(str(item["description"])))
		into.author = html.UnescapeString(names(first2(item["author"], item["creator"])))
		into.license = clean(first(str(item["license"]), str(mapOf(item["license"])["url"]), str(mapOf(item["license"])["name"])))
		into.link = str(item["url"])
		into.keywords = keywordsOf(item["keywords"])
	}
}

// items flattens JSON-LD: one object, a list, or a @graph.
func items(data any) []map[string]any {
	var out []map[string]any
	switch v := data.(type) {
	case []any:
		for _, x := range v {
			out = append(out, items(x)...)
		}
	case map[string]any:
		if graph, ok := v["@graph"]; ok {
			out = append(out, items(graph)...)
		}
		out = append(out, v)
	}
	return out
}

func mapOf(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func stringsOf(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func first2(a, b any) any {
	if a != nil {
		return a
	}
	return b
}

// names reads an author: a name, a person, or a list of them.
func names(v any) string {
	var out []string
	switch x := v.(type) {
	case string:
		if !strings.Contains(x, "://") {
			out = append(out, x)
		}
	case map[string]any:
		out = append(out, str(x["name"]))
	case []any:
		for _, e := range x {
			if n := names(e); n != "" {
				out = append(out, n)
			}
		}
	}
	var kept []string
	for _, n := range out {
		if n = clean(n); n != "" {
			kept = append(kept, n)
		}
	}
	return strings.Join(kept, ", ")
}

func keywordsOf(v any) []string {
	if s, ok := v.(string); ok {
		return splitKeywords(s)
	}
	var out []string
	for _, s := range stringsOf(v) {
		out = append(out, splitKeywords(s)...)
	}
	return out
}

func splitKeywords(s string) []string {
	var out []string
	for _, k := range strings.Split(s, ",") {
		if k = clean(k); k != "" && len(out) < 20 {
			out = append(out, k)
		}
	}
	return out
}

// readable is the text of an element as a reader sees it: one line per
// block, no scripts, menus or forms, at most maxText bytes.
func readable(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if b.Len() > maxText {
			return
		}
		switch n.Type {
		case html.TextNode:
			b.WriteString(n.Data)
			return
		case html.ElementNode:
			if skipped[n.DataAtom] || attr(n, "hidden") != "" || strings.EqualFold(attr(n, "aria-hidden"), "true") {
				return
			}
		}
		block := n.Type == html.ElementNode && blocks[n.DataAtom]
		if block {
			b.WriteString("\n")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if block {
			b.WriteString("\n")
		}
	}
	walk(n)
	var lines []string
	for _, l := range strings.Split(b.String(), "\n") {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			lines = append(lines, l)
		}
	}
	text := strings.Join(lines, "\n\n")
	if len(text) > maxText {
		cut := maxText
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "…"
	}
	return text
}

func textOf(n *html.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.TextNode {
			b.WriteString(c.Data)
		}
	}
	return clean(b.String())
}

// attr returns an attribute; one that is there without a value (hidden)
// gives a space, so "there" and "not there" differ.
func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			if a.Val == "" {
				return " "
			}
			return a.Val
		}
	}
	return ""
}

func hasWord(list, word string) bool {
	for _, w := range strings.Fields(list) {
		if w == word {
			return true
		}
	}
	return false
}

// clean trims, collapses spaces and drops what is not valid text.
func clean(s string) string {
	return strings.Join(strings.Fields(strings.ToValidUTF8(s, "")), " ")
}

func first(values ...string) string {
	for _, v := range values {
		if v = clean(v); v != "" {
			return v
		}
	}
	return ""
}

// absolute resolves a link against the page; only http(s) addresses count.
func absolute(base *url.URL, link string) string {
	link = strings.TrimSpace(link)
	if link == "" || !strings.Contains(link, "/") {
		return ""
	}
	u, err := base.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	u.Fragment = ""
	return u.String()
}

// licenseOf names a Creative Commons license by its address, as the form
// suggests it ("CC BY-SA 4.0"); other addresses stay as they are.
func licenseOf(link string) string {
	u, err := url.Parse(link)
	if err != nil || !strings.HasSuffix(strings.ToLower(u.Hostname()), "creativecommons.org") {
		return link
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch {
	case len(parts) >= 3 && parts[0] == "licenses":
		return "CC " + strings.ToUpper(parts[1]) + " " + parts[2]
	case len(parts) >= 3 && parts[0] == "publicdomain" && parts[1] == "zero":
		return "CC0 " + parts[2]
	}
	return link
}
