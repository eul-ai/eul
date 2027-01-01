package terminal

import (
	"bytes"
	"context"
	"encoding/base64"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/filesearch"
	"github.com/eul-ai/eul/sandbox"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
	"github.com/eul-ai/eul/terminal/text"
)

// testTerminal drives the terminal from the outside. Tests send it keys and
// session updates, then check the screen and what reached the session.
type testTerminal struct {
	t          testing.TB
	session    *fakeSession
	search     *fakeFileSearch
	controller *tuiController
	output     bytes.Buffer
}

func newTestTerminal(t testing.TB, width, height int, fake *fakeSession) *testTerminal {
	t.Helper()
	model, fake := newTestModel(width, height, fake)
	terminal := &testTerminal{
		t:       t,
		session: fake,
		search:  &fakeFileSearch{},
	}
	model.filePicker.searcher = terminal.search
	terminal.controller = newTUIController(model, &terminal.output)
	terminal.render()
	return terminal
}

func (terminal *testTerminal) render() {
	terminal.t.Helper()
	if err := terminal.controller.render(); err != nil {
		terminal.t.Fatal(err)
	}
}

func (terminal *testTerminal) key(key keys.Event) (bool, error) {
	exit, err := terminal.controller.handleKey(context.Background(), key)
	if err == nil {
		terminal.render()
	}
	return exit, err
}

// send presses a key once the permission prompt no longer ignores it.
func (terminal *testTerminal) send(key keys.Event) {
	terminal.t.Helper()
	terminal.controller.model.permission.shown = time.Time{}
	if exit, err := terminal.key(key); err != nil || exit {
		terminal.t.Fatalf("key %+v: exit=%t error=%v", key, exit, err)
	}
}

func (terminal *testTerminal) press(codes ...keys.Code) {
	terminal.t.Helper()
	for _, code := range codes {
		terminal.send(keys.Event{Code: code})
	}
}

func (terminal *testTerminal) typeText(value string) {
	terminal.t.Helper()
	terminal.send(keys.Event{Code: keys.Text, Text: value})
}

func (terminal *testTerminal) submit(text string) {
	terminal.t.Helper()
	terminal.typeText(text)
	terminal.press(keys.Enter)
}

// startTurn leaves the session working on a prompt.
func (terminal *testTerminal) startTurn() {
	terminal.t.Helper()
	terminal.submit("work")
	if !terminal.session.Running() {
		terminal.t.Fatal("turn did not start")
	}
}

func (terminal *testTerminal) mouse(kind keys.MouseKind, column, row int) {
	terminal.t.Helper()
	terminal.send(keys.Event{Code: keys.MouseInput, Mouse: keys.Mouse{Kind: kind, Column: column, Row: row}})
}

func (terminal *testTerminal) drag(fromColumn, fromRow, toColumn, toRow int) {
	terminal.t.Helper()
	terminal.mouse(keys.MousePress, fromColumn, fromRow)
	terminal.mouse(keys.MouseRelease, toColumn, toRow)
}

// deliver hands updates to the terminal without drawing them yet.
func (terminal *testTerminal) deliver(updates ...session.Update) {
	terminal.t.Helper()
	for _, update := range updates {
		if exit, err := terminal.controller.handleUpdate(context.Background(), update); err != nil || exit {
			terminal.t.Fatalf("update %+v: exit=%t error=%v", update, exit, err)
		}
	}
}

func (terminal *testTerminal) receive(updates ...session.Update) {
	terminal.t.Helper()
	terminal.deliver(updates...)
	terminal.render()
}

func (terminal *testTerminal) events(events ...agent.Event) {
	terminal.t.Helper()
	for _, event := range events {
		terminal.receive(terminal.session.event(event))
	}
}

// append adds an entry to the conversation without drawing it yet.
func (terminal *testTerminal) append(kind session.EntryKind, text string) {
	terminal.t.Helper()
	terminal.session.Append(kind, text)
	terminal.deliver(session.Update{Kind: session.UpdateEvent})
}

// requestNetwork asks for permission to run commands with network access.
func (terminal *testTerminal) requestNetwork(commands ...string) {
	terminal.t.Helper()
	requests := make([]sandbox.AccessRequest, len(commands))
	for index, command := range commands {
		requests[index] = sandbox.AccessRequest{Subject: command, Network: true}
	}
	terminal.requestAccess(requests...)
}

func (terminal *testTerminal) requestAccess(accesses ...sandbox.AccessRequest) {
	terminal.t.Helper()
	requests := make([]*session.PermissionRequest, len(accesses))
	for index, access := range accesses {
		requests[index] = &session.PermissionRequest{AccessRequest: access}
	}
	terminal.receive(terminal.session.request(requests...))
}

func (terminal *testTerminal) useAccount(message providerUsageMessage) {
	terminal.t.Helper()
	terminal.controller.handleProviderUsage(message)
	terminal.render()
}

func (terminal *testTerminal) tickSpinner() {
	terminal.controller.handleSpinner()
}

func (terminal *testTerminal) tickSelectionScroll() {
	terminal.t.Helper()
	terminal.controller.handleSelectionScroll()
	terminal.render()
}

func (terminal *testTerminal) tickUsageClock() {
	terminal.controller.handleUsageClock(context.Background())
}

func (terminal *testTerminal) resize(width, height int) {
	terminal.t.Helper()
	terminal.controller.resize(width, height)
	terminal.render()
}

func (terminal *testTerminal) clipboard(read func(context.Context) (agent.Image, error)) {
	terminal.controller.readClipboardImage = read
}

// awaitImage applies the result of a clipboard read.
func (terminal *testTerminal) awaitImage() {
	terminal.t.Helper()
	select {
	case image := <-terminal.controller.clipboardImages:
		terminal.controller.handleClipboardImage(image)
	case <-time.After(2 * time.Second):
		terminal.t.Fatal("clipboard image was not read")
	}
	terminal.render()
}

func (terminal *testTerminal) pasteImage(data []byte) {
	terminal.t.Helper()
	terminal.clipboard(func(context.Context) (agent.Image, error) {
		return agent.Image{MediaType: "image/png", Data: data}, nil
	})
	terminal.press(keys.CtrlV)
	terminal.awaitImage()
}

func (terminal *testTerminal) lastSearch() filesearch.Request {
	terminal.t.Helper()
	if len(terminal.search.requests) == 0 {
		terminal.t.Fatal("no files were searched")
	}
	return terminal.search.requests[len(terminal.search.requests)-1]
}

// answerSearch gives the result of the last file search.
func (terminal *testTerminal) answerSearch(state filesearch.State, matches ...filesearch.Match) {
	terminal.t.Helper()
	terminal.findFiles(filesearch.Result{ID: terminal.lastSearch().ID, State: state, Matches: matches})
}

func (terminal *testTerminal) findFiles(result filesearch.Result) {
	terminal.t.Helper()
	terminal.controller.handleFileSearch(result)
	terminal.render()
}

// drawn returns what an action writes to the terminal.
func (terminal *testTerminal) drawn(action func()) string {
	terminal.output.Reset()
	action()
	return terminal.output.String()
}

func (terminal *testTerminal) redraw() {
	terminal.t.Helper()
	terminal.controller.dirty = true
	terminal.render()
}

// requireFreshConversation checks that updating the screen step by step shows
// the same conversation as opening the session in a new terminal.
func (terminal *testTerminal) requireFreshConversation() {
	terminal.t.Helper()
	fresh := newTestTerminal(terminal.t, terminal.frame().width, terminal.frame().height, nil)
	fresh.conversation().setEntries(terminal.conversation().entries)
	fresh.conversation().setQueued(terminal.conversation().queued)
	fresh.redraw()

	if got, want := terminal.conversation().rows, fresh.conversation().rows; !reflect.DeepEqual(got, want) {
		terminal.t.Fatalf("conversation differs from a fresh terminal:\n%+v\nwant:\n%+v", got, want)
	}
}

func (terminal *testTerminal) conversation() *conversationView {
	return &terminal.controller.model.conversation
}

func (terminal *testTerminal) frame() terminalFrame {
	return terminal.controller.renderer.frame
}

func (terminal *testTerminal) screen() string {
	rows := make([]string, len(terminal.frame().rows))
	for index, row := range terminal.frame().rows {
		rows[index] = row.text
	}
	return strings.Join(rows, "\n")
}

func (terminal *testTerminal) status() string {
	return strings.TrimSpace(terminal.frame().rows[terminal.frame().layout.statusRow-1].text)
}

func (terminal *testTerminal) rowsAt(row, height int) []string {
	if height == 0 {
		return nil
	}
	rows := make([]string, height)
	for index := range rows {
		rows[index] = strings.TrimRight(terminal.frame().rows[row-1+index].text, " ")
	}
	return rows
}

// labeledRowsAt returns rows without the space around their label and content.
func (terminal *testTerminal) labeledRowsAt(row, height int) []string {
	if height == 0 {
		return nil
	}
	rows := make([]string, height)
	for index := range rows {
		current := terminal.frame().rows[row-1+index]
		label := strings.TrimSpace(text.Slice(current.text, 0, current.content.start))
		if label != "" {
			label += " "
		}
		rows[index] = label + strings.TrimRight(text.Slice(current.text, current.content.start, terminal.frame().width), " ")
	}
	return rows
}

func (terminal *testTerminal) inputRows() []string {
	return terminal.labeledRowsAt(terminal.frame().layout.inputRow, terminal.frame().layout.inputHeight)
}

func (terminal *testTerminal) pickerRows() []string {
	return terminal.labeledRowsAt(terminal.frame().layout.pickerRow, terminal.frame().layout.pickerHeight)
}

// messageRow is the text on the line above the input.
func (terminal *testTerminal) messageRow() string {
	return strings.Trim(terminal.rowsAt(terminal.frame().layout.messageRow, 1)[0], " ─")
}

func (terminal *testTerminal) requireActivity(want string) {
	terminal.t.Helper()
	active := text.Plain(activitySpans(terminal.controller.model))
	if !strings.Contains(active, want) || !strings.HasPrefix(terminal.messageRow(), active) {
		terminal.t.Fatalf("activity = %q, row = %q, want %q", active, terminal.messageRow(), want)
	}
}

// requireReady checks that there is no activity.
func (terminal *testTerminal) requireReady() {
	terminal.t.Helper()
	if active := activitySpans(terminal.controller.model); len(active) > 0 {
		terminal.t.Fatalf("activity = %q, want none", text.Plain(active))
	}
}

// requireMessage checks the text above the input that is not activity.
func (terminal *testTerminal) requireMessage(want string) {
	terminal.t.Helper()
	active := text.Plain(activitySpans(terminal.controller.model))
	message := strings.Trim(strings.TrimPrefix(terminal.messageRow(), active), " ─")
	if !strings.Contains(message, want) || message == "" {
		terminal.t.Fatalf("message = %q, want %q", message, want)
	}
}

// finishTool adds a tool call that has ended to the conversation.
func (terminal *testTerminal) finishTool(name string, presentation agent.ToolPresentation, isError bool) {
	terminal.t.Helper()
	terminal.session.transcript.Apply(agent.Event{
		Kind:         agent.EventToolEnd,
		Call:         agent.ToolCall{ID: name + strconv.Itoa(len(terminal.conversation().entries)), Name: name},
		Presentation: presentation,
		Result:       agent.ToolResult{IsError: isError, Presentation: &presentation},
	})
	terminal.receive(session.Update{Kind: session.UpdateEvent})
}

func (terminal *testTerminal) requireScreen(wants ...string) {
	terminal.t.Helper()
	for _, want := range wants {
		if !strings.Contains(terminal.screen(), want) {
			terminal.t.Fatalf("screen omits %q:\n%s", want, terminal.screen())
		}
	}
}

func (terminal *testTerminal) requireStatus(want string) {
	terminal.t.Helper()
	if !strings.Contains(terminal.status(), want) {
		terminal.t.Fatalf("status = %q, want %q", terminal.status(), want)
	}
}

func (terminal *testTerminal) requireInput(want string) {
	terminal.t.Helper()
	if got := terminal.session.draft.Input; got != want {
		terminal.t.Fatalf("input = %q, want %q", got, want)
	}
}

// requireInputRow checks the input as it is shown, which includes hints.
func (terminal *testTerminal) requireInputRow(want string) {
	terminal.t.Helper()
	if rows := terminal.inputRows(); len(rows) != 1 || rows[0] != want {
		terminal.t.Fatalf("input rows = %q, want %q", rows, want)
	}
}

var clipboardSequence = regexp.MustCompile("\x1b\\]52;c;([^\x07]*)\x07")

// copied returns the texts written to the system clipboard.
func (terminal *testTerminal) copied() []string {
	terminal.t.Helper()
	var copied []string
	for _, match := range clipboardSequence.FindAllStringSubmatch(terminal.output.String(), -1) {
		decoded, err := base64.StdEncoding.DecodeString(match[1])
		if err != nil {
			terminal.t.Fatal(err)
		}
		copied = append(copied, string(decoded))
	}
	return copied
}

type fakeFileSearch struct {
	requests []filesearch.Request
	canceled int
}

func (search *fakeFileSearch) Search(_ context.Context, request filesearch.Request) {
	search.requests = append(search.requests, request)
}

func (search *fakeFileSearch) Cancel() {
	search.canceled++
}

func encodeRow(row screenRow) string {
	var output strings.Builder
	row.write(&output)
	return output.String()
}

func encodeLine(line styledLine, width int) string {
	return encodeRow(line.fit(width))
}
