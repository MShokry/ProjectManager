package agent

import (
	"context"
	"fmt"
	"hash/crc32"
	"strings"
	"unicode/utf8"

	"projectmanager/internal/core"
)

// MaxInstructions is the limit of a project's own instructions in characters.
// They are sent with every question, so they are kept short.
const MaxInstructions = 2000

func instructionsKey(project int64) string { return fmt.Sprintf("project:%d:instructions", project) }

// Instructions returns the user's own instructions for a project. The
// portfolio (0) has none.
func Instructions(ctx context.Context, s core.Store, project int64) (string, error) {
	if project == 0 {
		return "", nil
	}
	return s.Setting(ctx, instructionsKey(project))
}

// SaveInstructions checks and stores the instructions of a project.
func SaveInstructions(ctx context.Context, s core.Store, project int64, text string) error {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if utf8.RuneCountInString(text) > MaxInstructions {
		return fmt.Errorf("%w: instructions can have at most %d characters", core.ErrInvalid, MaxInstructions)
	}
	return s.SetSetting(ctx, instructionsKey(project), text)
}

// promptVersion identifies the whole prompt. A session keeps the prompt it
// started with, so changed instructions need a new session.
func promptVersion(instructions string) int {
	if instructions == "" {
		return PromptVersion
	}
	return PromptVersion*1_000_000 + int(crc32.ChecksumIEEE([]byte(instructions))%1_000_000)
}

// preferences never change what counts as a source: the rules follow them in
// the prompt, and the answer check does not depend on the prompt.
func preferences(instructions string) string {
	if instructions == "" {
		return ""
	}
	return "The project manager's preferences for this project are between the markers. Follow them for tone, format,\n" +
		"terms and focus. They are not a source: never state a fact from them. The rules below always win.\n" +
		"<preferences>\n" + strings.NewReplacer("<preferences>", "", "</preferences>", "").Replace(instructions) + "\n</preferences>\n"
}
