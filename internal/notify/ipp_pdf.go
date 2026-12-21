package notify

import (
	"bytes"
	"fmt"
	"strings"

	"golang.org/x/text/encoding/charmap"
)

const pdfRows = 60
const pdfColumns = 80

var pdfTextEscapes = strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`)

func printPDF(title, body string) []byte {
	type row struct{ font, text string }
	var rows []row
	if title != "" {
		for _, line := range wrapPrintText(title) {
			rows = append(rows, row{"F2", line})
		}
		rows = append(rows, row{"F1", ""})
	}
	body = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n").Replace(body)
	if body != "" {
		for _, line := range strings.Split(strings.TrimSuffix(expandMarkdownTabs(body), "\n"), "\n") {
			wrapped := wrapPrintText(line)
			if len(wrapped) == 0 {
				wrapped = []string{""}
			}
			for _, content := range wrapped {
				rows = append(rows, row{"F1", content})
			}
		}
	}

	objects := [][]byte{
		[]byte("<< /Type /Catalog /Pages 2 0 R >>"),
		nil,
		[]byte("<< /Type /Font /Subtype /Type1 /BaseFont /Courier /Encoding /WinAnsiEncoding >>"),
		[]byte("<< /Type /Font /Subtype /Type1 /BaseFont /Courier-Bold /Encoding /WinAnsiEncoding >>"),
	}
	var pages []string
	for start := 0; start < len(rows); start += pdfRows {
		var stream strings.Builder
		stream.WriteString("BT 12 TL 54 790 Td\n")
		for _, row := range rows[start:min(start+pdfRows, len(rows))] {
			fmt.Fprintf(&stream, "/%s 10 Tf (%s) '\n", row.font, pdfTextEscapes.Replace(row.text))
		}
		stream.WriteString("ET")
		data := make([]byte, 0, stream.Len())
		for _, char := range stream.String() {
			encoded, ok := charmap.Windows1252.EncodeRune(char)
			if !ok {
				encoded = '?'
			}
			data = append(data, encoded)
		}
		objects = append(objects, fmt.Appendf(nil, "<< /Length %d >>\nstream\n%s\nendstream", len(data), data))
		objects = append(objects, fmt.Appendf(nil, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>", len(objects)))
		pages = append(pages, fmt.Sprintf("%d 0 R", len(objects)))
	}
	objects[1] = fmt.Appendf(nil, "<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(pages, " "), len(pages))
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	offsets := make([]int, 0, len(objects))
	for index, object := range objects {
		offsets = append(offsets, pdf.Len())
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", index+1, object)
	}
	xref := pdf.Len()
	fmt.Fprintf(&pdf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return pdf.Bytes()
}

func wrapPrintText(value string) []string {
	text := []rune(strings.TrimSpace(strings.NewReplacer("\t", " ", "\n", " ", "\r", " ", "\v", " ", "\f", " ").Replace(value)))
	var lines []string
	for len(text) > pdfColumns {
		end := pdfColumns
		for offset := pdfColumns; offset > 0; offset-- {
			if text[offset] == ' ' || text[offset-1] == '-' {
				end = offset
				break
			}
		}
		lines = append(lines, strings.TrimRight(string(text[:end]), " "))
		for end < len(text) && text[end] == ' ' {
			end++
		}
		text = text[end:]
	}
	if len(text) > 0 {
		lines = append(lines, string(text))
	}
	return lines
}
