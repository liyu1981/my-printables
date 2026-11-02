package imports

import (
	"strings"
	"testing"
)

func TestHTMLToMarkdown(t *testing.T) {
	html := `<h2>Hello</h2><p>This is <strong>bold</strong> and <a href="https://example.com/x">a link</a>.</p><ul><li>One</li><li>Two</li></ul><script>alert(1)</script><img src="https://example.com/a.png">`
	got := HTMLToMarkdown(html)
	for _, want := range []string{"## Hello", "**bold**", "[a link](https://example.com/x)", "- One", "- Two"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "alert") || strings.Contains(got, "img") {
		t.Errorf("unsafe markup survived: %q", got)
	}
}

func TestNormalizeDescriptionKeepsMarkdown(t *testing.T) {
	got := NormalizeDescription("## Title\n\nSome **markdown** text.")
	if got != "## Title\n\nSome **markdown** text." {
		t.Fatalf("unexpected: %q", got)
	}
}
