package protocol

import (
	"errors"
	"strings"
	"testing"
)

func TestReadSSE(t *testing.T) {
	stream := "event: update\r\ndata: first\r\ndata: second\r\n\r\n: ping\r\ndata: final"
	var events []string
	done, err := ReadSSE(strings.NewReader(stream), func(data []byte) (bool, error) {
		events = append(events, string(data))
		return string(data) == "final", nil
	})
	if err != nil || !done || len(events) != 2 || events[0] != "first\nsecond" || events[1] != "final" {
		t.Fatalf("done=%v events=%q error=%v", done, events, err)
	}

	done, err = ReadSSE(strings.NewReader("data: [DONE]\n\ndata: ignored\n\n"), func(data []byte) (bool, error) {
		return string(data) == "[DONE]", nil
	})
	if err != nil || !done {
		t.Fatalf("early stop: done=%v error=%v", done, err)
	}

	var crEvents []string
	done, err = ReadSSE(strings.NewReader("data: first\r\rdata: second\r\r"), func(data []byte) (bool, error) {
		crEvents = append(crEvents, string(data))
		return len(crEvents) == 2, nil
	})
	if err != nil || !done || len(crEvents) != 2 || crEvents[0] != "first" || crEvents[1] != "second" {
		t.Fatalf("CR events: done=%v events=%q error=%v", done, crEvents, err)
	}

	callbackErr := errors.New("callback failed")
	_, err = ReadSSE(strings.NewReader("data: value\n\n"), func([]byte) (bool, error) {
		return false, callbackErr
	})
	if !errors.Is(err, callbackErr) {
		t.Fatalf("callback error = %v", err)
	}

	oversized := "data: " + strings.Repeat("x", int(maxStreamBytes)) + "\n\n"
	_, err = ReadSSE(strings.NewReader(oversized), func([]byte) (bool, error) {
		return false, nil
	})
	if err == nil {
		t.Fatal("oversized SSE stream was accepted")
	}
}
