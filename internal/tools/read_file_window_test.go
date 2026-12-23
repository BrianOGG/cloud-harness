package tools

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReadWindowReportsActualCompleteOrPartialEndLine(t *testing.T) {
	for _, tc := range []struct {
		name, input      string
		end, next, total int
		partial          bool
	}{
		{"ends at newline", strings.Repeat("x\n", maxFileBytes/2) + "last\n", maxFileBytes / 2, maxFileBytes/2 + 1, maxFileBytes/2 + 1, false},
		{"ends inside multibyte rune", strings.Repeat("x", maxFileBytes-1) + "中\nlast", 1, 1, 2, true},
		{"ends inside huge second line", "first\n" + strings.Repeat("x", maxFileBytes*2), 2, 2, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := readTextWindow(context.Background(), strings.NewReader(tc.input), 1, 0, false)
			if err != nil || !out.Truncated || out.EndLine != tc.end || out.EndLinePartial != tc.partial || out.NextStartLine != tc.next || out.TotalLines != tc.total {
				t.Fatalf("end=%d partial=%v next=%d total=%d len=%d err=%v", out.EndLine, out.EndLinePartial, out.NextStartLine, out.TotalLines, len(out.Content), err)
			}
			if len(out.Content) > maxFileBytes || !utf8.ValidString(out.Content) {
				t.Fatal("output exceeds cap or isn't valid UTF-8")
			}
		})
	}
}

func TestReadWindowPreservesExplicitRangeAndCancellation(t *testing.T) {
	input := strings.Repeat("x", 2*maxFileBytes) + "\nsecond\nthird\n"
	out, err := readTextWindow(context.Background(), strings.NewReader(input), 2, 2, true)
	if err != nil || out.Content != "second" || out.EndLine != 2 || out.TotalLines != 3 || out.NextStartLine != 3 || out.EndLinePartial {
		t.Fatalf("range = %+v, %v", out, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := readTextWindow(ctx, strings.NewReader(input), 1, 0, false); err != context.Canceled {
		t.Fatalf("error = %v, want cancellation", err)
	}
}
