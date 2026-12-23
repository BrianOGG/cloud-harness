package tools

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"unicode/utf8"
)

type textWindow struct {
	Path           string `json:"path"`
	Content        string `json:"content"`
	TotalLines     int    `json:"total_lines"`
	StartLine      int    `json:"start_line"`
	EndLine        int    `json:"end_line"`
	EndLinePartial bool   `json:"end_line_partial,omitempty"`
	NextStartLine  int    `json:"next_start_line,omitempty"`
	Truncated      bool   `json:"truncated"`
	Notice         string `json:"notice,omitempty"`
}

// readTextWindow scans for line counts without holding the entire file (or an
// arbitrarily long single line) in memory. A zero end means through EOF.
func readTextWindow(ctx context.Context, input io.Reader, start, end int, ranged bool) (textWindow, error) {
	out := textWindow{}
	reader := bufio.NewReaderSize(input, 32<<10)
	var selected []byte
	var selectedBytes int64
	var selectedLast, firstOmitted byte
	line, started := 1, false
	for {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		part, err := reader.ReadSlice('\n')
		if len(part) > 0 {
			started = true
			if line >= start && (end == 0 || line <= end) {
				available := min(maxFileBytes-len(selected), len(part))
				if selectedBytes <= maxFileBytes && available < len(part) {
					firstOmitted = part[available]
				}
				selectedBytes += int64(len(part))
				selectedLast = part[len(part)-1]
				selected = append(selected, part[:available]...)
			}
		}
		switch err {
		case nil:
			out.TotalLines++
			line++
			started = false
		case bufio.ErrBufferFull:
			continue
		case io.EOF:
			if started {
				out.TotalLines++
			}
		default:
			return out, err
		}
		if err == io.EOF {
			break
		}
	}
	if start > out.TotalLines {
		if start > 1 {
			out.StartLine = start
			out.Truncated = true
			out.Notice = fmt.Sprintf("truncated: requested start_line %d exceeds total_lines %d", start, out.TotalLines)
		}
		return out, nil
	}
	out.StartLine = start
	out.EndLine = out.TotalLines
	if end > 0 {
		out.EndLine = min(out.EndLine, end)
	}
	// A requested range preserves line content but omits its closing LF.
	// When truncation lands inside a rune, discard that incomplete rune.
	if ranged && selectedLast == '\n' {
		selectedBytes--
	}
	sizeTruncated := selectedBytes > maxFileBytes
	if sizeTruncated {
		selected = completeUTF8Prefix(selected)
		lines := bytes.Count(selected, []byte{'\n'})
		out.EndLine = start + lines - 1
		if len(selected) != 0 && selected[len(selected)-1] != '\n' {
			out.EndLine++
			out.EndLinePartial = firstOmitted != '\n'
		}
	}
	if ranged {
		selected = bytes.TrimSuffix(selected, []byte{'\n'})
	}
	out.Content = string(selected)
	out.Truncated = start > 1 || out.EndLine < out.TotalLines || sizeTruncated
	if sizeTruncated {
		out.Notice = fmt.Sprintf("truncated: content capped at %d bytes (1MiB limit); file has %d total lines", maxFileBytes, out.TotalLines)
		if out.EndLinePartial {
			out.NextStartLine = out.EndLine
		} else if out.EndLine < out.TotalLines {
			out.NextStartLine = max(start, out.EndLine+1)
		}
	} else if out.Truncated {
		out.Notice = fmt.Sprintf("truncated: showing lines %d-%d of %d total lines", out.StartLine, out.EndLine, out.TotalLines)
		if out.EndLine < out.TotalLines {
			out.NextStartLine = out.EndLine + 1
		}
	}
	return out, nil
}

func completeUTF8Prefix(data []byte) []byte {
	for i := len(data) - 1; i >= 0 && i >= len(data)-utf8.UTFMax; i-- {
		if utf8.RuneStart(data[i]) {
			if !utf8.FullRune(data[i:]) {
				return data[:i]
			}
			break
		}
	}
	return data
}
