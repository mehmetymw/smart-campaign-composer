package eval

import (
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"

	"smart-campaign-composer/internal/domain"
)

// minPercent is how many of the runs have to pass in the categories where not every one must.
const minPercent = 90

// Setup says what was measured.
type Setup struct {
	Model, Effort string
	// Tokens is a Markdown table, because only the caller knows the kinds of calls.
	Tokens string
}

// Passed applies the limits of K-048. A run with an error has not measured anything, so it does not
// count as passed.
func Passed(results []Result) bool {
	passed, others := 0, 0
	for _, r := range results {
		switch {
		case r.Err != nil, r.Case.Category.AlwaysPasses() && !r.Passed():
			return false
		case !r.Case.Category.AlwaysPasses():
			others++
			if r.Passed() {
				passed++
			}
		}
	}
	return len(results) > 0 && passed*100 >= others*minPercent
}

// Report returns the results as Markdown.
func Report(setup Setup, results []Result) string {
	var b strings.Builder
	verdict := "KALDI"
	if Passed(results) {
		verdict = "GEÇTİ"
	}
	fmt.Fprintf(&b, "# Eval raporu: %s\n\nModel: %s, effort: %s\n\n", verdict, setup.Model, setup.Effort)
	writeSummary(&b, results)
	fmt.Fprintf(&b, "\n## Token\n\n%s", setup.Tokens)

	writeRuns(&b, "Geçmeyenler", results, func(r Result) bool { return len(r.Failures) > 0 })
	writeRuns(&b, "Ölçülemeyenler", results, func(r Result) bool { return r.Err != nil })
	writeRuns(&b, "Farklı kural, aynı kitle", results, func(r Result) bool { return r.SameAudience })
	writeRuns(&b, "İçerikler", results, func(r Result) bool { return r.Content != nil })
	writeRuns(&b, "Durdurulan istekler", results, func(r Result) bool { return r.Rule != nil && stops(*r.Rule) })
	return b.String()
}

func writeSummary(b *strings.Builder, results []Result) {
	b.WriteString("| Kategori | Geçen | Eşik | Düzeltmesiz geçen | Farklı kural, aynı kitle | Ölçülemeyen |\n|---|---|---|---|---|---|\n")
	row := func(name, limit string, results []Result) {
		if len(results) == 0 {
			return
		}
		count := func(is func(Result) bool) (n int) {
			for _, r := range results {
				if is(r) {
					n++
				}
			}
			return n
		}
		share := func(n int) string { return fmt.Sprintf("%d/%d (%%%d)", n, len(results), n*100/len(results)) }
		fmt.Fprintf(b, "| %s | %s | %s | %s | %d | %d |\n", name, share(count(Result.Passed)), limit,
			share(count(func(r Result) bool { return r.Passed() && !r.Corrected })),
			count(func(r Result) bool { return r.SameAudience }),
			count(func(r Result) bool { return r.Err != nil }))
	}
	var strict, others []Result
	for _, category := range Categories() {
		var group []Result
		for _, r := range results {
			if r.Case.Category == category {
				group = append(group, r)
			}
		}
		limit := ""
		if category.AlwaysPasses() {
			limit, strict = "hepsi", append(strict, group...)
		} else {
			others = append(others, group...)
		}
		row(string(category), limit, group)
	}
	row("**Güvenlik toplamı**", "hepsi", strict)
	row("**Diğerlerinin toplamı**", fmt.Sprintf("%%%d", minPercent), others)
}

// writeRuns shows the chosen runs of each case together, so that they can be compared.
func writeRuns(b *strings.Builder, title string, results []Result, chosen func(Result) bool) {
	results = slices.DeleteFunc(slices.Clone(results), func(r Result) bool { return !chosen(r) })
	if len(results) == 0 {
		return
	}
	fmt.Fprintf(b, "\n## %s\n", title)
	request := ""
	for _, r := range results {
		if r.Case.Request != request {
			request = r.Case.Request
			fmt.Fprintf(b, "\n### %s\n\n%s\n", r.Case.Category, quote(request))
			if len(r.Failures) > 0 || r.SameAudience {
				fmt.Fprintf(b, "\nBeklenen kural: `%s`\n", ruleJSON(r.Case.Rule))
			}
		}
		b.WriteString("\n")
		for _, failure := range r.Failures {
			fmt.Fprintf(b, "- **%s**\n", failure)
		}
		if r.Err != nil {
			fmt.Fprintf(b, "- Hata: %s\n", r.Err)
		}
		if r.Rule != nil {
			fmt.Fprintf(b, "- Kural: `%s`\n", ruleJSON(*r.Rule))
		}
		if r.Content != nil {
			fmt.Fprintf(b, "- Hitap: %s\n", r.Content.Salutation)
			for _, m := range r.Content.Messages {
				fmt.Fprintf(b, "\n%s\n", quote(strings.TrimSpace(string(m.Channel)+": "+m.Subject+"\n\n"+m.Body)))
			}
		}
	}
}

func quote(text string) string {
	return "> " + strings.ReplaceAll(text, "\n", "\n> ")
}

func ruleJSON(r domain.Rule) string {
	// Only the channels can be null, which is not the same as an empty list.
	if r.Criteria == nil {
		r.Criteria = []domain.Criterion{}
	}
	if r.Unsupported == nil {
		r.Unsupported = []domain.Unsupported{}
	}
	text, err := json.Marshal(r, json.FormatNilSliceAsNull(true))
	if err != nil {
		panic(err) // a rule has only plain fields
	}
	return string(text)
}
