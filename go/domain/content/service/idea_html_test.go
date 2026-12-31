package service

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

const oldImage = "/media/public?key=images/editor/image/old/original"
const oldGroup = "images/editor/image/old"

func TestIdeaHTML(t *testing.T) {
	for tag, key := range map[string]string{"a": "href", "blockquote": "cite", "col": "width", "colgroup": "span", "img": "alt", "ol": "start", "q": "cite", "table": "summary", "td": "rowspan", "th": "scope", "ul": "type"} {
		if !ideaAttribute(tag, html.Attribute{Key: key}) || ideaAttribute(tag, html.Attribute{Key: "onclick"}) || ideaAttribute(tag, html.Attribute{Key: key, Namespace: "xlink"}) {
			t.Fatal(tag, key)
		}
	}
	if out, err := CleanHelpHTML("  "); err != nil || out != "" {
		t.Fatal(out, err)
	}
	if _, err := CleanHelpHTML(strings.Repeat("<div>", 520)); err == nil {
		t.Fatal("excessive nesting")
	}
	removed := map[string]string{oldGroup: oldImage}
	raw := "<!--skip--><svg></svg><script>hidden</script><figure><img alt='gone' src='" + oldImage + "'></figure><img><a class='x' href='" + oldImage + "'>old</a>"
	raw += `<figure><img src="https://example.test/a"></figure><section class="story" bad="x">A &amp; B<br><custom>plain</custom></section><a href="bad&#10;:x">link</a><q cite="https://example.test/b">cite</q><table><colgroup><col></colgroup></table>`
	out, plain, err := cleanIdeaHTML(raw, removed)
	if err != nil || strings.Join(strings.Fields(plain), " ") != "A & B plain linkcite" || strings.Count(out, "<figure>") != 1 || strings.Contains(out, "href=") || strings.Contains(out, "bad=") || !strings.Contains(out, `<section class="story">A &amp; B<br>plain</section>`) {
		t.Fatal(out, plain, err)
	}
	if got, err := CleanHelpHTML(`<a href="relative">x</a><img src="blob:id">`); err != nil || got != `<a>x</a><img src="blob:id">` {
		t.Fatal(got, err)
	}
	for _, url := range []string{"ref", "/path", "http://example.test", "https://example.test", "mailto:user@example.test", "ftp://example.test"} {
		if !ideaURL("a", url, false) {
			t.Error(url)
		}
	}
	if !ideaURL("img", "data:image/png;base64,abc", false) || ideaURL("img", "blob:id", false) || ideaURL("a", "data:text/plain,x", false) {
		t.Fatal("scheme handling")
	}
}
