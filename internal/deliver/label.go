package deliver

import (
	"cmp"
	"fmt"
	"strings"

	"ask-board/internal/inbox"
)

func Text(q inbox.Question, m inbox.Message, isCopy bool, owner string) string {
	label, subject := "[ask-board] ", fmt.Sprintf(`your question %d "%s"`, q.ID, q.Title)
	if isCopy {
		label += "Copy: "
		subject = fmt.Sprintf(`question %d "%s" from %s`, q.ID, q.Title, cmp.Or(q.Asker.Name, q.Asker.String()))
	}

	switch m.Kind {
	case "later":
		return label + owner + " marked " + subject + " as Later. Go on without the answer for now."
	case "close":
		s := label + owner + " closed " + subject + ". No answer will come. Continue your current work."
		if m.Text != "" {
			s += "\nNote: " + m.Text
		}
		return s
	}

	lines := []string{label + owner + " answered " + subject + ":"}
	if m.Option > 0 && m.Option <= len(q.Options) {
		opt := q.Options[m.Option-1]
		if !strings.HasSuffix(opt, ".") && !strings.HasSuffix(opt, "?") && !strings.HasSuffix(opt, "!") {
			opt += "."
		}
		lines = append(lines, fmt.Sprintf("Option %d: %s", m.Option, opt))
		if m.Text != "" {
			lines = append(lines, "Note: "+m.Text)
		}
	} else if m.Text != "" {
		lines = append(lines, m.Text)
	}
	switch {
	case isCopy:
		lines = append(lines, "Continue your current work.")
	case q.Draft != nil:
		lines = append(lines, fmt.Sprintf("Continue your current work. If %s asks for changes, send the new version with reply_on_question and a draft, and keep the question open. An approval covers the text only; it does not by itself mean that you may send it. After the approval, call close_question with number %d.", owner, q.ID))
	default:
		lines = append(lines, fmt.Sprintf("Continue your current work. When you have acted on this answer, call close_question with number %d. Call reply_on_question only if you need more.", q.ID))
	}
	return strings.Join(lines, "\n")
}
