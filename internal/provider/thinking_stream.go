package provider

import (
	"strings"
	"unicode"
)

// thinkingStream classifies chat-completions content while it is still
// arriving. Explicit think blocks are withheld as they stream. At the start
// of an implicit-reasoning-capable stream, visible-looking text is held until
// structured reasoning or the first resolved think tag determines whether it
// is an Agnes-style implicit reasoning block. Once text has been published it
// cannot be retracted, so a later orphan close never reclassifies it.
type thinkingStream struct {
	implicitOpen bool
	depth        int
	tagged       bool
	finalized    bool

	buf     string
	pending strings.Builder
	visible strings.Builder
	hidden  strings.Builder
	tail    strings.Builder

	dropLeading bool
	out         func(string)
}

func newThinkingStream(implicit bool, out func(string)) *thinkingStream {
	return &thinkingStream{implicitOpen: implicit, out: out}
}

func (s *thinkingStream) write(content string) {
	if content == "" || s.finalized {
		return
	}
	s.buf += content
	s.scan(false)
}

// structuredReasoning means content is not an implicit Agnes reasoning block:
// the endpoint already supplies reasoning in its separate field. Anything held
// only for that ambiguity can be published now.
func (s *thinkingStream) structuredReasoning() {
	if s.finalized || !s.implicitOpen {
		return
	}
	s.implicitOpen = false
	pending := s.pending.String()
	s.pending.Reset()
	s.appendVisible(pending)
}

func (s *thinkingStream) finish() (text, reasoning string, tagged bool) {
	if s.finalized {
		return s.visible.String(), strings.TrimSpace(s.hidden.String()), s.tagged
	}
	s.finalized = true
	s.scan(true)
	if s.implicitOpen {
		s.implicitOpen = false
		pending := s.pending.String()
		s.pending.Reset()
		s.appendVisible(pending)
	}
	if s.tail.Len() > 0 {
		// When a think tag was present the tagged representation trims trailing
		// whitespace. Otherwise it is ordinary visible text and must be kept.
		if !s.tagged {
			s.commitVisible(s.tail.String())
		}
		s.tail.Reset()
	}
	return s.visible.String(), strings.TrimSpace(s.hidden.String()), s.tagged
}

func (s *thinkingStream) scan(final bool) {
	for len(s.buf) > 0 {
		buf := s.buf
		idx := strings.IndexByte(buf, '<')
		if idx < 0 {
			s.consumeText(buf)
			s.buf = ""
			continue
		}
		if idx > 0 {
			s.consumeText(buf[:idx])
			s.buf = buf[idx:]
			continue
		}

		closing, size, complete, partial := scanThinkTag(buf)
		if complete {
			s.buf = buf[size:]
			s.handleTag(closing)
			continue
		}
		if partial && !final {
			return
		}
		// A '<' that cannot complete a think tag is ordinary text. At end of
		// stream a partial tag is ordinary text as well; it was never published
		// early because it could still have become a tag.
		s.consumeText("<")
		s.buf = buf[1:]
	}
}

// scanThinkTag recognizes exactly <think> and </think>, case-insensitively.
// partial means the input is a proper prefix of one of those tags.
func scanThinkTag(buf string) (closing bool, size int, complete, partial bool) {
	for _, target := range []string{"</think>", "<think>"} {
		n := len(target)
		if len(buf) < n {
			if strings.EqualFold(buf, target[:len(buf)]) {
				return target[1] == '/', 0, false, true
			}
			continue
		}
		if strings.EqualFold(buf[:n], target) {
			return target[1] == '/', n, true, false
		}
	}
	return false, 0, false, false
}

func (s *thinkingStream) handleTag(closing bool) {
	if !s.tagged {
		s.tagged = true
		// Whitespace before the first visible non-whitespace is trimmed in the
		// tagged representation. If no visible text has been committed yet, that
		// trimming can still be represented incrementally.
		s.dropLeading = s.visible.Len() == 0
	}
	if closing {
		switch {
		case s.depth > 0:
			s.depth--
		case s.implicitOpen:
			// An orphan close at the start of an implicit-capable stream closes
			// reasoning that the chat template opened out of band (Agnes). The
			// still-unpublished prefix is private and is never emitted.
			s.hidden.WriteString(s.pending.String())
			s.pending.Reset()
			s.implicitOpen = false
		}
		// Orphan closes after classification has already been resolved cannot
		// retract published visible text. They are treated as markup noise and
		// stripped rather than dumping the answer into private reasoning.
		return
	}
	if s.implicitOpen {
		// An explicit opening tag resolves the initial ambiguity. The prefix
		// before it is visible, while the explicitly opened body is private.
		s.implicitOpen = false
		pending := s.pending.String()
		s.pending.Reset()
		s.appendVisible(pending)
	}
	s.depth++
}

func (s *thinkingStream) consumeText(text string) {
	if text == "" {
		return
	}
	if s.depth > 0 {
		s.hidden.WriteString(text)
		return
	}
	s.appendVisible(text)
}

func (s *thinkingStream) appendVisible(text string) {
	if text == "" {
		return
	}
	if s.implicitOpen {
		s.pending.WriteString(text)
		return
	}
	if s.dropLeading {
		text = strings.TrimLeftFunc(text, unicode.IsSpace)
		if text == "" {
			return
		}
		s.dropLeading = false
		s.tail.Reset()
	}
	if !s.tagged {
		// Untagged text preserves both chunk boundaries and whitespace exactly.
		s.commitVisible(text)
		return
	}

	combined := s.tail.String() + text
	s.tail.Reset()
	commit := strings.TrimRightFunc(combined, unicode.IsSpace)
	if commit == "" {
		s.tail.WriteString(combined)
		return
	}
	s.commitVisible(commit)
	s.tail.WriteString(combined[len(commit):])
}

func (s *thinkingStream) commitVisible(text string) {
	if text == "" {
		return
	}
	s.visible.WriteString(text)
	if s.out != nil {
		s.out(text)
	}
}
