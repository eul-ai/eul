package terminal

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
)

func TestClipboardImageLimitFitsRequestLimit(t *testing.T) {
	encodedSize := int64(math.Ceil(float64(maxAttachedImagesTotalBytes)/3) * 4)
	if encodedSize >= 32*1024*1024 {
		t.Fatalf("encoded image size = %d", encodedSize)
	}
}

func TestClipboardImageCountIsLimited(t *testing.T) {
	terminal := newTestTerminal(t, 200, 24, nil)
	for range maxAttachedImages {
		terminal.pasteImage([]byte("png"))
	}
	terminal.requireLabel("you")
	terminal.press(keys.CtrlV)
	terminal.requireMessage(errTooManyImages.Error())
	terminal.press(keys.Enter)
	if images := len(terminal.session.sent[0]); images != maxAttachedImages {
		t.Fatalf("sent %d images", images)
	}
}

func TestClipboardImageSizeIsLimited(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.pasteImage(make([]byte, maxAttachedImagesTotalBytes))
	terminal.pasteImage([]byte("png"))
	terminal.requireMessage(errImagesTooLarge.Error())
	terminal.requireInputRows("you " + imageAttachmentLabel)
}

func TestClipboardFailureIsReported(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.clipboard(func(context.Context) (agent.Image, error) { return agent.Image{}, errors.New("no image") })
	terminal.press(keys.CtrlV)
	terminal.awaitImage()
	terminal.requireMessage("no image")
	terminal.requireInputRows("you ")
}

func TestClipboardImageKeepsItsPlaceWhileLoading(t *testing.T) {
	release := make(chan struct{})
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.startTurn()
	terminal.clipboard(func(context.Context) (agent.Image, error) {
		<-release
		return agent.Image{MediaType: "image/png", Data: []byte("png")}, nil
	})
	terminal.typeText("before ")
	terminal.press(keys.CtrlV)
	terminal.typeText(" after")
	terminal.requireInputRows("⠋ thinking before [loading image] after")

	close(release)
	terminal.awaitImage()
	terminal.requireInputRows("⠋ thinking before " + imageAttachmentLabel + " after")
	terminal.requireLabel("thinking")
	terminal.press(keys.Enter)
	want := agent.Content{textPart("before "), imagePart("png"), textPart(" after")}
	if queue := terminal.session.queue; len(queue) != 1 || !equalContent(queue[0], want) {
		t.Fatalf("queue = %+v", queue)
	}
}

func TestRemovingLoadingImageCancelsRead(t *testing.T) {
	for _, test := range []struct {
		name string
		keys []keys.Code
		want string
	}{
		{name: "clear", keys: []keys.Code{keys.CtrlC}},
		{name: "backspace", keys: []keys.Code{keys.Backspace}, want: "draft"},
		{name: "delete", keys: []keys.Code{keys.Left, keys.Delete}, want: "draft"},
		{name: "history", keys: []keys.Code{keys.Up, keys.Down}, want: "draft"},
		{name: "submit", keys: []keys.Code{keys.Enter}},
	} {
		t.Run(test.name, func(t *testing.T) {
			canceled := make(chan struct{})
			terminal := newTestTerminal(t, 80, 24, &fakeSession{info: session.Info{History: []string{"old prompt"}}})
			terminal.clipboard(func(ctx context.Context) (agent.Image, error) {
				<-ctx.Done()
				close(canceled)
				return agent.Image{}, ctx.Err()
			})
			terminal.typeText("draft")
			terminal.press(keys.CtrlV)
			terminal.press(test.keys...)
			<-canceled
			terminal.requireInput(test.want)
			if test.name == "submit" {
				requireSent(t, terminal, agent.Content{textPart("draft")})
			}
		})
	}
}
