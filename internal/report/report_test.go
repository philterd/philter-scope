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
	"fmt"
	"strings"
	"testing"

	"github.com/philterd/philterscope/pkg/model"
)

func TestGenerateStandaloneReport(t *testing.T) {
	result := model.AuditResult{
		TotalDocuments: 1,
		Recall:         0.9,
		Precision:      0.8,
		F1Score:        0.85,
		Details: []model.Result{
			{Filename: "test.txt", Expected: "Hello World", Actual: "Hello REDACTED", TP: 1},
		},
	}

	report, err := GenerateStandaloneReport(result, false)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	if !strings.Contains(report, "<title>PhilterScope Evaluation</title>") {
		t.Error("Report missing expected title")
	}

	if !strings.Contains(report, "test.txt") {
		t.Error("Report missing filename")
	}

	// Check if JSON data is embedded
	if !strings.Contains(report, `"total_documents":1`) {
		t.Errorf("Report missing JSON data (checked for '\"total_documents\":1')\nGot: %s", report)
	}
}

func TestObfuscateAuditResult(t *testing.T) {
	res := model.AuditResult{
		Details: []model.Result{
			{
				Filename: "test.txt",
				Expected: "My name is John Doe.",
				Actual:   "My name is John Doe.",
				Spans: []model.Span{
					{Text: "John Doe", CharacterStart: 11, CharacterEnd: 19, Label: "NAME"},
				},
				Overlaps: []model.Overlap{
					{
						Golden: model.Span{Text: "John Doe", CharacterStart: 11, CharacterEnd: 19},
						Actual: model.Span{Text: "John Doe", CharacterStart: 11, CharacterEnd: 19},
						Type:   "EXACT",
					},
				},
			},
		},
	}

	obfuscated := ObfuscateAuditResult(res)
	tag := hashText("John Doe")

	if obfuscated.Details[0].Expected != "My name is "+tag+"." {
		t.Errorf("Expected obfuscated 'Expected' text to be %q, got %q", "My name is "+tag+".", obfuscated.Details[0].Expected)
	}

	if obfuscated.Details[0].Actual != "My name is "+tag+"." {
		t.Errorf("Expected obfuscated 'Actual' text to be %q, got %q", "My name is "+tag+".", obfuscated.Details[0].Actual)
	}

	if obfuscated.Details[0].Spans[0].Text != tag {
		t.Errorf("Expected obfuscated span text to be %q, got %q", tag, obfuscated.Details[0].Spans[0].Text)
	}

	if obfuscated.Details[0].Spans[0].CharacterEnd != 16 {
		t.Errorf("Expected obfuscated span characterEnd to be 16, got %d", obfuscated.Details[0].Spans[0].CharacterEnd)
	}

	if obfuscated.Details[0].Overlaps[0].Golden.Text != tag {
		t.Errorf("Expected obfuscated golden span text to be %q, got %q", tag, obfuscated.Details[0].Overlaps[0].Golden.Text)
	}

	if obfuscated.Details[0].Overlaps[0].Golden.CharacterEnd != 16 {
		t.Errorf("Expected obfuscated golden span characterEnd to be 16, got %d", obfuscated.Details[0].Overlaps[0].Golden.CharacterEnd)
	}
}

func TestObfuscatePhilterOutput(t *testing.T) {
	// Span offsets index the original text, and Philter's output differs from
	// it wherever a replacement is a different length from what it replaced.
	person := model.Span{Text: "Bob Jones", CharacterStart: 11, CharacterEnd: 20, FilterType: "PERSON", Replacement: "{{{REDACTED-person}}}"}
	firstName := model.Span{Text: "John", CharacterStart: 11, CharacterEnd: 15, FilterType: "PERSON", Replacement: "{{{REDACTED-person}}}"}
	noReplacement := model.Span{Text: "John Doe", CharacterStart: 11, CharacterEnd: 19, FilterType: "PERSON"}

	tests := []struct {
		name         string
		result       model.Result
		wantExpected string
		wantActual   string
		hidden       []string
	}{
		{
			name: "span Philter missed",
			result: model.Result{
				Expected: "My name is Bob Jones and I live in New York.",
				Actual:   "My name is {{{REDACTED-person}}} and I live in New York.",
				Spans:    []model.Span{person},
				Overlaps: []model.Overlap{
					{Golden: model.Span{Text: "Bob Jones", CharacterStart: 11, CharacterEnd: 20, Label: "NAME"}, Actual: person, Type: model.OverlapExact},
					{Golden: model.Span{Text: "New York", CharacterStart: 35, CharacterEnd: 43, Label: "LOCATION"}, Type: model.OverlapNone},
				},
			},
			wantExpected: "My name is " + hashText("Bob Jones") + " and I live in " + hashText("New York") + ".",
			wantActual:   "My name is {{{REDACTED-person}}} and I live in " + hashText("New York") + ".",
			hidden:       []string{"Bob", "Jones", "New York"},
		},
		{
			name: "span Philter redacted in part",
			result: model.Result{
				Expected: "My name is John Doe.",
				Actual:   "My name is {{{REDACTED-person}}} Doe.",
				Spans:    []model.Span{firstName},
				Overlaps: []model.Overlap{
					{Golden: model.Span{Text: "John Doe", CharacterStart: 11, CharacterEnd: 19, Label: "NAME"}, Actual: firstName, Type: model.OverlapPartial},
				},
			},
			wantExpected: "My name is " + hashText("John Doe") + ".",
			wantActual:   "My name is {{{REDACTED-person}}}" + hashText(" Doe") + ".",
			hidden:       []string{"John", "Doe"},
		},
		{
			name: "label without its text",
			result: model.Result{
				Expected: "Call 555-0199 now.",
				Actual:   "Call 555-0199 now.",
				Overlaps: []model.Overlap{
					{Golden: model.Span{CharacterStart: 5, CharacterEnd: 13, Label: "PHONE"}, Type: model.OverlapNone},
				},
			},
			wantExpected: "Call " + hashText("555-0199") + " now.",
			wantActual:   "Call " + hashText("555-0199") + " now.",
			hidden:       []string{"555-0199"},
		},
		{
			name: "detected span without a replacement",
			result: model.Result{
				Expected: "My name is John Doe.",
				Actual:   "My name is *****.",
				Spans:    []model.Span{noReplacement},
				Overlaps: []model.Overlap{
					{Golden: model.Span{Text: "John Doe", CharacterStart: 11, CharacterEnd: 19, Label: "NAME"}, Actual: noReplacement, Type: model.OverlapExact},
				},
			},
			wantExpected: "My name is " + hashText("John Doe") + ".",
			wantActual:   "My name is " + hashText("John Doe") + ".",
			hidden:       []string{"John", "Doe"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// What each span should point at once obfuscated: a detected span
			// at its replacement in the Philter output, a golden span at its
			// tag in the original text.
			var wantSpans, wantGolden []string
			for _, s := range tt.result.Spans {
				want := s.Replacement
				if want == "" {
					want = hashText(tt.result.Expected[s.CharacterStart:s.CharacterEnd])
				}
				wantSpans = append(wantSpans, want)
			}
			for _, o := range tt.result.Overlaps {
				wantGolden = append(wantGolden, hashText(tt.result.Expected[o.Golden.CharacterStart:o.Golden.CharacterEnd]))
			}

			got := ObfuscateAuditResult(model.AuditResult{Details: []model.Result{tt.result}}).Details[0]

			if got.Expected != tt.wantExpected {
				t.Errorf("Expected = %q, want %q", got.Expected, tt.wantExpected)
			}
			if got.Actual != tt.wantActual {
				t.Errorf("Actual = %q, want %q", got.Actual, tt.wantActual)
			}
			for _, text := range tt.hidden {
				if strings.Contains(got.Expected, text) || strings.Contains(got.Actual, text) {
					t.Errorf("%q is still readable: Expected %q, Actual %q", text, got.Expected, got.Actual)
				}
			}

			for i, s := range got.Spans {
				if at := slice(got.Actual, s); at != wantSpans[i] {
					t.Errorf("detected span %d points at %q in the Philter output, want %q", i, at, wantSpans[i])
				}
			}
			for i, o := range got.Overlaps {
				if at := slice(got.Expected, o.Golden); at != wantGolden[i] {
					t.Errorf("golden span %d points at %q in the original, want %q", i, at, wantGolden[i])
				}
			}
		})
	}
}

// slice returns the text a span points at, or a marker if it points outside.
func slice(text string, s model.Span) string {
	if s.CharacterStart < 0 || s.CharacterStart > s.CharacterEnd || s.CharacterEnd > len(text) {
		return fmt.Sprintf("<out of range [%d, %d)>", s.CharacterStart, s.CharacterEnd)
	}
	return text[s.CharacterStart:s.CharacterEnd]
}

// A tag depends on the key as well as the text, so it cannot be matched by
// hashing candidate values without the key.
func TestHashTextIsKeyed(t *testing.T) {
	saved := tagKey
	defer func() { tagKey = saved }()

	tagKey = []byte("first key")
	first := hashText("10001")
	if again := hashText("10001"); again != first {
		t.Fatalf("the same text and key gave %q and %q", first, again)
	}
	tagKey = []byte("second key")
	if second := hashText("10001"); second == first {
		t.Errorf("two keys gave the same tag %q", first)
	}
	if len(first) != 5 {
		t.Errorf("expected a five-character tag, got %q", first)
	}
}
