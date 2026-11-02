package imports

import (
	"html"
	"regexp"
	"strings"
)

var (
	scriptRE  = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script>`)
	styleRE   = regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style>`)
	linkRE    = regexp.MustCompile(`(?is)<a\b[^>]*href=["']([^"']+)["'][^>]*>(.*?)</a>`)
	headingRE = regexp.MustCompile(`(?is)<h([1-6])\b[^>]*>(.*?)</h[1-6]>`)
	imgRE     = regexp.MustCompile(`(?is)<img\b[^>]*>`)
	tagRE     = regexp.MustCompile(`(?is)<[^>]+>`)
	spaceRE   = regexp.MustCompile(`[ \t]+`)
	nlRE      = regexp.MustCompile(`\n{3,}`)
	brRE      = regexp.MustCompile(`(?is)<br\s*/?>`)
	liRE      = regexp.MustCompile(`(?is)<li\b[^>]*>`)
	pRE       = regexp.MustCompile(`(?is)</p\s*>`)
	divRE     = regexp.MustCompile(`(?is)</div\s*>`)
	boldOpen  = regexp.MustCompile(`(?is)<(strong|b)\b[^>]*>`)
	boldClose = regexp.MustCompile(`(?is)</(strong|b)\s*>`)
	emOpen    = regexp.MustCompile(`(?is)<(em|i)\b[^>]*>`)
	emClose   = regexp.MustCompile(`(?is)</(em|i)\s*>`)
	codeOpen  = regexp.MustCompile(`(?is)<code\b[^>]*>`)
	codeClose = regexp.MustCompile(`(?is)</code\s*>`)
)

// HTMLToMarkdown converts a provider description to sanitized Markdown.
// It intentionally drops images: the app's CSP does not allow remote images,
// and description images are not part of the model gallery.
func HTMLToMarkdown(raw string) string {
	s := raw
	s = scriptRE.ReplaceAllString(s, "")
	s = styleRE.ReplaceAllString(s, "")
	s = headingRE.ReplaceAllStringFunc(s, func(m string) string {
		sub := headingRE.FindStringSubmatch(m)
		if len(sub) < 3 {
			return m
		}
		level := int(sub[1][0] - '0')
		return "\n\n" + strings.Repeat("#", level) + " " + strings.TrimSpace(sub[2]) + "\n\n"
	})
	s = linkRE.ReplaceAllString(s, "[$2]($1)")
	s = imgRE.ReplaceAllString(s, "")
	s = brRE.ReplaceAllString(s, "\n")
	s = liRE.ReplaceAllString(s, "\n- ")
	s = strings.ReplaceAll(s, "</li>", "\n")
	s = pRE.ReplaceAllString(s, "\n\n")
	s = divRE.ReplaceAllString(s, "\n")
	s = boldOpen.ReplaceAllString(s, "**")
	s = boldClose.ReplaceAllString(s, "**")
	s = emOpen.ReplaceAllString(s, "*")
	s = emClose.ReplaceAllString(s, "*")
	s = codeOpen.ReplaceAllString(s, "`")
	s = codeClose.ReplaceAllString(s, "`")
	s = tagRE.ReplaceAllString(s, "")
	return cleanMarkdown(html.UnescapeString(s))
}

// NormalizeDescription keeps Markdown from providers that already use it and
// runs the HTML converter when the text looks like markup.
func NormalizeDescription(raw string) string {
	lower := strings.ToLower(raw)
	if strings.Contains(lower, "<p") || strings.Contains(lower, "<br") || strings.Contains(lower, "<div") || strings.Contains(lower, "<a ") {
		return HTMLToMarkdown(raw)
	}
	return cleanMarkdown(html.UnescapeString(raw))
}

func cleanMarkdown(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = spaceRE.ReplaceAllString(s, " ")
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	s = strings.Join(lines, "\n")
	s = nlRE.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}
