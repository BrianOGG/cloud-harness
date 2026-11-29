package context

import (
	"bytes"
	"errors"
	"unicode/utf8"
)

// ValidateSkillImport checks the document before offering to create a local
// skill. As with SaveSkillDocument on creation, its frontmatter names it.
func ValidateSkillImport(content []byte) error {
	if len(content) > MaxSkillBytes || !utf8.Valid(content) {
		return errors.New("SKILL.md 必须是 64 KiB 以内的 UTF-8 文本")
	}
	_, err := parseSkill("", bytes.NewReader(content))
	return err
}
