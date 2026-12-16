package report

import (
	"encoding/csv"
	"fmt"
	"io"
	"strings"

	"github.com/Patience-dot-devl/gocrawl/internal/analyze/extract"
	"github.com/Patience-dot-devl/gocrawl/internal/atomicfile"
)

// WriteExtractionCSV writes the extracted values as a wide CSV: a url column, then one column
// per rule. A rule that kept several values on some page gets numbered columns ("price 1",
// "price 2", ...) up to the most values it kept on any page. A last "truncated" column says
// whether a page's values were cut. Cells get the same formula-injection guard as the issue CSV.
func WriteExtractionCSV(w io.Writer, t *extract.Table) error {
	cw := csv.NewWriter(w)
	defer cw.Flush()
	if t == nil {
		return cw.Error()
	}
	width := make([]int, len(t.Rules))
	for i, r := range t.Rules {
		width[i] = 1
		for _, p := range t.Pages {
			width[i] = max(width[i], len(p.Values[r.Name]))
		}
	}
	header := []string{"url"}
	for i, r := range t.Rules {
		if width[i] == 1 {
			header = append(header, r.Name)
			continue
		}
		for n := 1; n <= width[i]; n++ {
			header = append(header, fmt.Sprintf("%s %d", r.Name, n))
		}
	}
	header = append(header, "truncated")
	if err := cw.Write(sanitizeRow(header)); err != nil {
		return err
	}
	for _, p := range t.Pages {
		row := []string{p.URL}
		for i, r := range t.Rules {
			vals := p.Values[r.Name]
			for n := range width[i] {
				v := ""
				if n < len(vals) {
					v = vals[n]
				}
				row = append(row, v)
			}
		}
		row = append(row, fmt.Sprint(p.Truncated))
		if err := cw.Write(sanitizeRow(row)); err != nil {
			return err
		}
	}
	return cw.Error()
}

// WriteExtractionCSVFile writes WriteExtractionCSV's output to path atomically, so a failed
// write leaves an earlier file intact.
func WriteExtractionCSVFile(path string, t *extract.Table) error {
	return atomicfile.Write(path, 0o644, func(w io.Writer) error { return WriteExtractionCSV(w, t) })
}

func sanitizeRow(row []string) []string {
	for i, v := range row {
		row[i] = sanitizeCSVField(v)
	}
	return row
}

// extractCell is one cell of the HTML report's extraction table.
type extractCell struct {
	Values []string
}

// extractCells returns page's cells in rule order, for the HTML template.
func extractCells(t *extract.Table, p extract.PageValues) []extractCell {
	cells := make([]extractCell, len(t.Rules))
	for i, r := range t.Rules {
		cells[i] = extractCell{Values: p.Values[r.Name]}
	}
	return cells
}

// ruleSummary is how the HTML report describes a rule's kind, e.g. "css · attr content".
func ruleSummary(r extract.RuleInfo) string {
	parts := []string{r.Type, r.Value}
	if r.Attribute != "" {
		parts = append(parts, r.Attribute)
	}
	if r.Group > 0 {
		parts = append(parts, fmt.Sprintf("group %d", r.Group))
	}
	if r.Source != "" {
		parts = append(parts, "source "+r.Source)
	}
	if r.Required {
		parts = append(parts, "required")
	}
	if r.Forbidden {
		parts = append(parts, "forbidden")
	}
	return strings.Join(parts, " · ")
}
