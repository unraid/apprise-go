package notify

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/gomarkdown/markdown/html"
)

var notificationFenceOpening = regexp.MustCompile("^(~{3,}|`{3,}) *(?:\\{([^}]*)\\}|(?:\\.?([\\p{L}\\p{N}_#.+-]+) *)?(?:hl_lines=(?:\"[^\"]*\"|'[^']*') *)?)$")
var notificationFenceAttribute = regexp.MustCompile(`[^ =}]+="[^"]*"|[^ =}]+='[^']*'|[^ =}]+=[^ =}]+|[^ =}]+`)

// Python-Markdown's fenced_code extension recognizes only unindented, matching
// fences before parsing the rest of the Markdown. Nested or indented fences
// continue through normal Markdown parsing as ordinary text.
func preprocessNotificationFences(markdown string) (string, string) {
	if !strings.Contains(markdown, "```") && !strings.Contains(markdown, "~~~") {
		return markdown, ""
	}

	markdown = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(markdown)
	lines := strings.Split(markdown, "\n")
	// Index the nearest closing line for each opener in one pass, so an
	// input with many unmatched fences does not rescan the remaining text.
	closers := make(map[string]int)
	ends := make([]int, len(lines))
	for i := len(lines) - 1; i >= 0; i-- {
		match := notificationFenceOpening.FindStringSubmatch(lines[i])
		if match == nil {
			continue
		}
		marker := match[1]
		ends[i] = closers[marker]
		if strings.TrimRight(lines[i], " ") == marker {
			closers[marker] = i
		}
	}

	// Distinguish generated fence HTML from raw pre elements in the input.
	attr := ` data-apprise-fence=""`
	for i := 1; strings.Contains(markdown, attr); i++ {
		attr = ` data-apprise-fence="` + strconv.Itoa(i) + `"`
	}
	var out strings.Builder
	for i := 0; i < len(lines); i++ {
		end := ends[i]
		if end == 0 {
			out.WriteString(lines[i])
			if i < len(lines)-1 {
				out.WriteByte('\n')
			}
			continue
		}
		match := notificationFenceOpening.FindStringSubmatch(lines[i])
		writeNotificationFence(&out, attr, match[2], match[3], lines[i+1:end])
		i = end
	}
	return out.String(), attr
}

func writeNotificationFence(out *strings.Builder, marker, attrs, language string, code []string) {
	var id string
	var classes []string
	for _, attr := range notificationFenceAttribute.FindAllString(attrs, -1) {
		switch {
		case strings.HasPrefix(attr, "id="):
			id = strings.Trim(attr[3:], "\"'")
		case strings.Contains(attr, "="):
			// Without attr_list or CodeHilite, Python ignores these.
		case strings.HasPrefix(attr, "#"):
			id = attr[1:]
		case strings.HasPrefix(attr, "."):
			classes = append(classes, attr[1:])
		}
	}
	if len(classes) > 0 {
		language, classes = classes[0], classes[1:]
	}

	out.WriteString("\n<pre" + marker)
	if id != "" {
		out.WriteString(` id="`)
		html.EscapeHTML(out, []byte(id))
		out.WriteByte('"')
	}
	if len(classes) > 0 {
		out.WriteString(` class="`)
		html.EscapeHTML(out, []byte(strings.Join(classes, " ")))
		out.WriteByte('"')
	}
	out.WriteString("><code")
	if language != "" {
		out.WriteString(` class="language-`)
		html.EscapeHTML(out, []byte(language))
		out.WriteByte('"')
	}
	out.WriteByte('>')
	for _, line := range code {
		if strings.Trim(line, " ") != "" {
			html.EscapeHTML(out, []byte(line))
		}
		out.WriteByte('\n')
	}
	out.WriteString("</code></pre>\n\n")
}
