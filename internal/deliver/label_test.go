package deliver

import (
	"testing"

	"ask-board/internal/inbox"
)

func question12() inbox.Question {
	return inbox.Question{
		ID: 12, Title: "Which database for the cache?", Options: []string{"SQLite", "Keep Redis."},
		Asker: inbox.Address{Kind: "t3", ID: "T1"},
	}
}

func question3() inbox.Question {
	return inbox.Question{ID: 3, Title: "T", Options: []string{"A"}, Asker: inbox.Address{Kind: "t3", ID: "T1"}}
}

func TestTextAnswer(t *testing.T) {
	m := inbox.Message{Author: "owner", Kind: "text", Option: 1}
	want := "[ask-board] Dana answered your question 3 \"T\":\n" +
		"Option 1: A.\n" +
		"Continue your current work. When you have acted on this answer, call close_question with number 3. Call reply_on_question only if you need more."
	if got := Text(question3(), m, false, "Dana"); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestTextLater(t *testing.T) {
	want := `[ask-board] Dana marked your question 3 "T" as Later. Go on without the answer for now.`
	if got := Text(question3(), inbox.Message{Author: "owner", Kind: "later"}, false, "Dana"); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestTextClose(t *testing.T) {
	want := `[ask-board] Dana closed your question 3 "T". No answer will come. Continue your current work.`
	if got := Text(question3(), inbox.Message{Author: "owner", Kind: "close"}, false, "Dana"); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestTextVariants(t *testing.T) {
	drafted := question3()
	drafted.Draft = &inbox.Draft{Text: "v1", Version: 1}
	named := question12()
	named.Asker.Name = "cache work"
	cases := []struct {
		name string
		q    inbox.Question
		m    inbox.Message
		copy bool
		want string
	}{
		{
			name: "a draft approval is not a word to send",
			q:    drafted,
			m:    inbox.Message{Author: "owner", Kind: "text", Option: 1},
			want: "[ask-board] Dana answered your question 3 \"T\":\n" +
				"Option 1: A.\n" +
				"Continue your current work. If Dana asks for changes, send the new version with reply_on_question and a draft, and keep the question open. An approval covers the text only; it does not by itself mean that you may send it. After the approval, call close_question with number 3.",
		},
		{
			name: "option only, ending in a period",
			q:    question12(),
			m:    inbox.Message{Author: "owner", Kind: "text", Option: 2},
			want: "[ask-board] Dana answered your question 12 \"Which database for the cache?\":\n" +
				"Option 2: Keep Redis.\n" +
				"Continue your current work. When you have acted on this answer, call close_question with number 12. Call reply_on_question only if you need more.",
		},
		{
			name: "text only",
			q:    question12(),
			m:    inbox.Message{Author: "owner", Kind: "text", Text: "Neither.\nUse files."},
			want: "[ask-board] Dana answered your question 12 \"Which database for the cache?\":\n" +
				"Neither.\nUse files.\n" +
				"Continue your current work. When you have acted on this answer, call close_question with number 12. Call reply_on_question only if you need more.",
		},
		{
			name: "close with note",
			q:    question12(),
			m:    inbox.Message{Author: "owner", Kind: "close", Text: "decided in the call"},
			want: "[ask-board] Dana closed your question 12 \"Which database for the cache?\". No answer will come. Continue your current work.\n" +
				"Note: decided in the call",
		},
		{
			name: "copy of an answer",
			q:    named,
			m:    inbox.Message{Author: "owner", Kind: "text", Option: 1, Text: "keep it in the repo folder."},
			copy: true,
			want: "[ask-board] Copy: Dana answered question 12 \"Which database for the cache?\" from cache work:\n" +
				"Option 1: SQLite.\n" +
				"Note: keep it in the repo folder.\n" +
				"Continue your current work.",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Text(c.q, c.m, c.copy, "Dana"); got != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}
