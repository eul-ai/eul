package terminal

import (
	"context"

	"github.com/eul-ai/eul/agent"
)

type clipboardImage struct {
	requestID uint64
	image     agent.Image
	err       error
}

// pasteImage reserves a place in the input for the image on the clipboard,
// which is read in the background.
func (c *tuiController) pasteImage(ctx context.Context) {
	if attached, _ := c.model.editor.images(); attached+len(c.clipboardRequests) >= maxAttachedImages {
		setInputError(c.model, errTooManyImages)
		return
	}

	c.nextClipboardID++
	requestID := c.nextClipboardID
	ctx, cancel := context.WithCancel(ctx)
	c.clipboardRequests[requestID] = cancel
	c.model.editor.reserveImage(requestID)
	c.model.clearInputPickers()

	read, images := c.readClipboardImage, c.clipboardImages
	go func() {
		image, err := read(ctx)
		select {
		case images <- clipboardImage{requestID: requestID, image: image, err: err}:
		case <-ctx.Done():
		}
	}()
}

func (c *tuiController) handleClipboardImage(result clipboardImage) {
	cancel, active := c.clipboardRequests[result.requestID]
	if !active {
		return
	}
	cancel()
	delete(c.clipboardRequests, result.requestID)

	c.dirty = true
	err := result.err
	if err == nil {
		err = c.model.editor.resolveImage(result.requestID, result.image)
	}
	if err != nil {
		c.model.editor.removePendingImage(result.requestID)
		setInputError(c.model, err)
		return
	}
	c.model.clearInputPickers()
	if !c.model.running {
		c.model.activity = activity{kind: activityReady}
	}
}

// cancelRemovedImages stops reading images that are no longer in the input.
func (c *tuiController) cancelRemovedImages() {
	for requestID, cancel := range c.clipboardRequests {
		if c.model.editor.pendingImage(requestID) < 0 {
			cancel()
			delete(c.clipboardRequests, requestID)
		}
	}
}
