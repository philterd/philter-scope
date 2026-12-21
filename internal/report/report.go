// Copyright 2026 Philterd, LLC.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package report

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"slices"

	"github.com/philterd/philterscope/pkg/model"
)

//go:embed index.html
var staticAssets embed.FS

// Template parses the evaluation UI page. The serving binary renders it with no data so the page
// loads results through the API; GenerateStandaloneReport renders it with one result embedded.
func Template() (*template.Template, error) {
	return template.ParseFS(staticAssets, "index.html")
}

// GenerateStandaloneReport creates a self-contained HTML file.
func GenerateStandaloneReport(result model.AuditResult, privacyMode bool) (string, error) {
	tmpl, err := Template()
	if err != nil {
		return "", err
	}

	if privacyMode {
		result = ObfuscateAuditResult(result)
	}

	reportJSON, _ := json.Marshal(result)
	data := struct {
		ReportJSON template.JS
	}{
		ReportJSON: template.JS(reportJSON),
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", err
	}

	return buf.String(), nil
}

// ObfuscateAuditResult redacts PII from the audit result.
func ObfuscateAuditResult(res model.AuditResult) model.AuditResult {
	for i := range res.Details {
		res.Details[i] = obfuscateResult(res.Details[i])
	}
	return res
}

// tagKey keys the tags privacy mode shows in place of span text. It is random
// for each process, so a tag cannot be matched by hashing candidate values: a
// plain hash of a ZIP code or a date can be reversed by trying them all. The
// same text gets the same tag within a process, and a different one after a
// restart.
var tagKey = func() []byte {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic("report: no randomness for the privacy tag key: " + err.Error())
	}
	return key
}()

// hashText returns the tag privacy mode shows in place of text: the first five
// hex characters of its HMAC-SHA256 under tagKey.
func hashText(text string) string {
	if text == "" {
		return ""
	}
	mac := hmac.New(sha256.New, tagKey)
	mac.Write([]byte(text))
	return hex.EncodeToString(mac.Sum(nil))[:5]
}

// obfuscateResult replaces the text of every labeled and detected span with
// its tag. Span offsets index the original text, not Philter's output, where
// each replacement shifts the text after it. So the Philter output is rebuilt
// from the original text and the detected spans' replacements, rather than
// tagged at offsets that do not point into it.
func obfuscateResult(r model.Result) model.Result {
	// The ranges of the original text to hide, sorted and merged.
	var hidden []textRange
	hide := func(s model.Span) {
		if s.CharacterStart < s.CharacterEnd {
			hidden = append(hidden, textRange{start: s.CharacterStart, end: s.CharacterEnd})
		}
	}
	for _, s := range r.Spans {
		hide(s)
	}
	for _, o := range r.Overlaps {
		hide(o.Golden)
		hide(o.Actual)
	}
	hidden = mergeRanges(clampRanges(hidden, len(r.Expected)))

	// Where Philter replaced text, by the spans it applied.
	var replaced []textRange
	for _, s := range r.Spans {
		if s.CharacterStart < s.CharacterEnd {
			replaced = append(replaced, textRange{start: s.CharacterStart, end: s.CharacterEnd, replacement: s.Replacement})
		}
	}
	replaced = clampRanges(replaced, len(r.Expected))
	slices.SortFunc(replaced, func(a, b textRange) int { return a.start - b.start })

	expected, inExpected := obfuscateText(r.Expected, nil, hidden)
	actual, inActual := obfuscateText(r.Expected, replaced, hidden)

	r.Expected = expected
	r.Actual = actual

	for i := range r.Spans {
		r.Spans[i] = moveSpan(r.Spans[i], inActual)
	}
	for i := range r.Overlaps {
		r.Overlaps[i].Golden = moveSpan(r.Overlaps[i].Golden, inExpected)
		r.Overlaps[i].Actual = moveSpan(r.Overlaps[i].Actual, inActual)
	}

	return r
}

// textRange is a range of the original text. A replaced range also carries
// Philter's replacement for it.
type textRange struct {
	start, end  int
	replacement string
}

// clampRanges drops the ranges that start past the end of the text and cuts
// the rest at its end.
func clampRanges(ranges []textRange, length int) []textRange {
	var clamped []textRange
	for _, t := range ranges {
		t.start = max(t.start, 0)
		t.end = min(t.end, length)
		if t.start < t.end {
			clamped = append(clamped, t)
		}
	}
	return clamped
}

// mergeRanges sorts ranges and merges the ones that overlap.
func mergeRanges(ranges []textRange) []textRange {
	slices.SortFunc(ranges, func(a, b textRange) int {
		if a.start != b.start {
			return a.start - b.start
		}
		return a.end - b.end
	})
	var merged []textRange
	for _, t := range ranges {
		if n := len(merged); n > 0 && t.start < merged[n-1].end {
			merged[n-1].end = max(merged[n-1].end, t.end)
			continue
		}
		merged = append(merged, t)
	}
	return merged
}

// piece is a range of the original text and what it became in the output.
type piece struct {
	start, end       int
	outStart, outEnd int
	kept             bool // copied as it is, so offsets inside it move by a constant
}

// obfuscateText writes text with each replaced range swapped for its
// replacement and every other hidden character swapped for the tag of the run
// it is in. A replaced range without a replacement, as in a report written
// before Philter returned them, gets the tag of its text. It returns the output
// and a function that moves an offset in text to the output: a start offset
// inside a replaced or tagged run moves to the run's start, and an end offset
// to its end.
func obfuscateText(text string, replaced, hidden []textRange) (string, func(offset int, isEnd bool) int) {
	var buf bytes.Buffer
	var pieces []piece
	write := func(start, end int, out string, kept bool) {
		outStart := buf.Len()
		buf.WriteString(out)
		pieces = append(pieces, piece{start: start, end: end, outStart: outStart, outEnd: buf.Len(), kept: kept})
	}

	// keep writes text[from:to], tagging the parts of it that are hidden.
	keep := func(from, to int) {
		for _, h := range hidden {
			if h.end <= from {
				continue
			}
			if h.start >= to {
				break
			}
			if h.start > from {
				write(from, h.start, text[from:h.start], true)
				from = h.start
			}
			end := min(h.end, to)
			write(from, end, hashText(text[from:end]), false)
			from = end
		}
		if from < to {
			write(from, to, text[from:to], true)
		}
	}

	pos := 0
	for _, rep := range replaced {
		if rep.start < pos {
			// Overlaps a range already replaced. Philter does not apply
			// overlapping spans, so tag the rest rather than guess.
			if rep.end > pos {
				write(pos, rep.end, hashText(text[pos:rep.end]), false)
				pos = rep.end
			}
			continue
		}
		keep(pos, rep.start)
		out := rep.replacement
		if out == "" {
			out = hashText(text[rep.start:rep.end])
		}
		write(rep.start, rep.end, out, false)
		pos = rep.end
	}
	keep(pos, len(text))

	length := buf.Len()
	move := func(offset int, isEnd bool) int {
		for _, p := range pieces {
			if offset >= p.end {
				continue
			}
			if offset <= p.start {
				return p.outStart
			}
			if p.kept {
				return p.outStart + offset - p.start
			}
			if isEnd {
				return p.outEnd
			}
			return p.outStart
		}
		return length
	}

	return buf.String(), move
}

// moveSpan moves a span to the obfuscated text and replaces its text with its
// tag.
func moveSpan(s model.Span, move func(offset int, isEnd bool) int) model.Span {
	s.CharacterStart, s.CharacterEnd = move(s.CharacterStart, false), move(s.CharacterEnd, true)
	s.Text = hashText(s.Text)
	return s
}
