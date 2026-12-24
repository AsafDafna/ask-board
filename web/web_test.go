package web

import (
	"encoding/json"
	"maps"
	"os/exec"
	"strings"
	"testing"
	"testing/fstest"
)

func TestVersionFollowsThePageFiles(t *testing.T) {
	page := func(name, script string) string {
		return version(fstest.MapFS{"static/" + name: {Data: []byte(script)}})
	}
	v := page("app.js", "a")
	if v == "" || v != page("app.js", "a") {
		t.Fatalf("version %q is empty or not stable", v)
	}
	if v == page("app.js", "b") || v == page("sw.js", "a") {
		t.Fatal("the version stays the same when a page file changes")
	}
}

// runPage runs app.js in macOS's own JavaScript engine, with stand-ins for the browser, then the test's steps.
func runPage(t *testing.T, steps string, result any) {
	t.Helper()
	app, err := Static.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/usr/bin/osascript", "-l", "JavaScript", "-")
	cmd.Stdin = strings.NewReader("(() => {\n" + browser + string(app) + steps + "\n})()")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("osascript: %v\n%s", err, out)
	}
	if err := json.Unmarshal(out, result); err != nil {
		t.Fatalf("result %s: %v", out, err)
	}
}

const browser = `
class Node {
  constructor() {
    Object.assign(this, { value: '', textContent: '', dataset: {}, style: {}, children: [], childNodes: [], on: {}, attrs: {} });
    this.classList = { add() {}, remove() {}, toggle() {} };
  }
  addEventListener(name, f) { this.on[name] = f; }
  setAttribute(name, value) { this.attrs[name] = value; }
  getAttribute(name) { return this.attrs[name] ?? null; }
  querySelector() { return new Node(); }
  querySelectorAll() { return []; }
  append() {}
  prepend() {}
  before() {}
  after() {}
  insertBefore() {}
  replaceChildren() {}
  remove() {}
  focus() {}
  contains() { return false; }
  closest() { return null; }
}
let reloads = 0;
const location = { hash: '', reload() { reloads++; } };
const window = new Node();
const navigator = {};
const document = Object.assign(new Node(), { getElementById: () => new Node(), createElement: () => new Node(), createTextNode: () => new Node(), body: new Node(), activeElement: null });
const EventSource = class extends Node {};
const setInterval = () => 0, setTimeout = () => 0, clearTimeout = () => {};
const question = { id: 1, title: 'Which cache?', body: '', options: ['SQLite', 'Redis'], messages: [], state: 'open', createdAt: '2026-12-08T09:00:00Z' };
`

func TestAnswerBoxKeepsFollowingItsText(t *testing.T) {
	var got struct{ Start, NewLine string }
	runPage(t, `
const { text } = createQuestion(question);
const start = text.dir;
// What iOS does for a new line typed while the keyboard is on Hebrew (WebKit's Editor::setBaseWritingDirection).
text.value = 'No\n';
text.dir = 'rtl';
text.on.input({ inputType: 'formatSetBlockTextDirection', data: 'rtl' });
return JSON.stringify({ start, newLine: text.dir });`, &got)
	if got.Start != "auto" || got.NewLine != "auto" {
		t.Fatalf("direction %q at the start and %q after iOS changed it, want auto for both", got.Start, got.NewLine)
	}
}

func TestOldPageReloads(t *testing.T) {
	var got map[string]int
	runPage(t, `
const got = {};
const step = (name, version, state = 'open') => {
  reloads = 0;
  render({ version, notSent: [], groups: [], answered: [], later: [{ ...question, state }], unfold: 0 });
  got[name] = reloads;
};
step('first', 'v1');
step('same version', 'v1');
const rec = questions.get(1);
rec.text.value = 'half an answer';
step('typed', 'v2');
rec.text.value = '';
rec.busy = true;
step('sending', 'v2');
rec.busy = false;
pressOption(rec, rec.options[0]);
step('picked', 'v2');
step('picked, then closed', 'v2', 'closed');
pressOption(rec, null);
alertsButton.disabled = true;
step('turning alerts on', 'v2');
alertsButton.disabled = false;
step('nothing unsent', 'v2');
return JSON.stringify(got);`, &got)
	want := map[string]int{
		"first": 0, "same version": 0, "typed": 0, "sending": 0, "picked": 0, "turning alerts on": 0,
		"picked, then closed": 1, "nothing unsent": 1,
	}
	if !maps.Equal(got, want) {
		t.Fatalf("reloads by step: %v, want %v", got, want)
	}
}
