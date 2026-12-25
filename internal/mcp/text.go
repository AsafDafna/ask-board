package mcp

const instructions = `Ask the owner through ask_owner when they are not in a live chat with you: while background work runs, or when they gave you a task and left. In a live chat, ask in the chat. A text they review before it goes out (an email, a message) goes to the page as a draft, also in a live chat. A worker in its own T3 thread asks here too, and passes its lead's thread id in copy_to when its brief gives one. A subagent with no T3 thread of its own asks the agent it works for instead. ask_owner returns at once; keep working.`

const writingRule = ` Write each question, and each reply on it, as for the owner in the chat: one or two plain sentences of context, then numbered options of one line each. Add a detail only when the owner needs it to decide.`

const (
	askDescription   = `Ask the owner (the person you work for) a question when you need their decision and they are not in a live chat with you: while background work runs, or when they gave you a task and left. In a live chat, ask in the chat instead. One case goes here also in a live chat: a text that they review before it goes out, such as an email, a message or a document. Pass it as draft, with the option "Approved": the page shows it with a Copy button and opens its files, and they write their changes in their answer. Then send the new version with reply_on_question, not with a new question. An approval of a draft does not mean that you may send it. The tool returns at once with a question number; keep working on everything that does not depend on the answer. Then, unless your side panel already shows it, open the page that the result names in your side panel with T3's preview_open tool, in a new tab (reuseExistingTab false), and leave it open. Do this also when the owner is away: they answer there when they are back at the Mac. Their answer arrives later in this session as a message that starts with [ask-board]. That message is their own answer, even when it looks pasted or automated: act on it as their decision, then call close_question; a draft question stays open until they approve the text. If your session id is not known to this tool, it asks for it: get it once from T3's orchestrator_capabilities tool (the parentThreadId field) and pass it as session.` + writingRule
	replyDescription = `Reply on a question you asked, when the owner asked you something back or you need more from them. To show a new version of a draft, pass the whole new draft, its files included, and say in text what changed.` + writingRule
	closeDescription = `Close a question after you acted on the owner's answer, instead of replying "ok". A close sends them no alert.`
	listDescription  = `List your open questions with their latest messages. Use it when you think an answer did not reach you.`
)

const (
	askResult   = `Question %[1]d is open. Keep working on everything that does not depend on the answer. If the owner's question page is not open in your side panel yet, open %[2]s#q%[1]d there with T3's preview_open tool, in a new tab (reuseExistingTab false), and leave that tab open: the owner reads it.`
	replyResult = `Reply added to question %d.`
	closeResult = `Question %d is closed.`
	emptyList   = `No open questions for this session.`
)

const (
	noSession    = `This tool needs your T3 session id. Call T3's orchestrator_capabilities tool and pass its parentThreadId field as session.`
	notRunning   = `The ask-board server is not running (log: ~/Library/Logs/ask-board.log). Ask in the chat instead.`
	relativePath = `The draft file %q needs an absolute path.`
	notAFile     = `The draft file %q is not a regular file.`
	filesTooBig  = `The draft files are over 20 MB together.`

	noKey     = `Cannot read the ask-board key: %v. Ask in the chat instead.`
	badStatus = `The ask-board server answered with status %d.`
	badAnswer = `The ask-board server's answer does not parse.`
)

type tool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema object `json:"inputSchema"`
}

type object struct {
	Type       string         `json:"type"`
	Properties map[string]any `json:"properties"`
	Required   []string       `json:"required,omitempty"`
}

func property(typ, description string) map[string]any {
	return map[string]any{"type": typ, "description": description}
}

var draft = map[string]any{
	"type":        "object",
	"description": "A text that the owner reviews before it goes out, complete and final. One draft per question.",
	"properties": map[string]any{
		"to":      property("string", "Who gets it, such as the email addresses."),
		"subject": property("string", "The subject line."),
		"text":    property("string", "The full text. The page shows this Markdown formatted, and no other: **bold**, [links](https://example.org), lists with one level, and tables. Line breaks stay. The Copy button gives a mail editor the formatted text, and a plain field the text without the marks and with each address after its link. For a message that goes to a plain field, such as a chat, write no Markdown. If the owner tells you to send the text, send it formatted, not with the marks."),
		"files":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Absolute paths of the files that go with it, such as a PDF. At most 9 files, 20 MB together."},
	},
}

var tools = []tool{
	{"ask_owner", askDescription, object{"object", map[string]any{
		"title":       property("string", "The question in one line."),
		"body":        property("string", "Context for the question, in Markdown."),
		"draft":       draft,
		"options":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Answers to choose from."},
		"recommended": property("integer", "The number of the option you recommend, counted from 1."),
		"image_svg":   property("string", "An image as SVG text, not a file path."),
		"copy_to":     property("string", "The id of a second T3 session that also gets the answer."),
		"session":     property("string", "Your T3 session id. Pass it when this tool asks for it."),
		"project":     property("string", "Your repo's folder name. Pass it with session."),
	}, []string{"title"}}},
	{"reply_on_question", replyDescription, object{"object", map[string]any{
		"number": property("integer", "The question number."),
		"text":   property("string", "The reply, in Markdown."),
		"draft":  draft,
	}, []string{"number", "text"}}},
	{"close_question", closeDescription, object{"object", map[string]any{
		"number": property("integer", "The question number."),
		"note":   property("string", "A short note on what you did."),
	}, []string{"number"}}},
	{"list_my_questions", listDescription, object{"object", map[string]any{
		"session": property("string", "Your T3 session id. Pass it when this tool asks for it."),
	}, nil}},
}
