package httpclient

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCloneNoRedirectsCopiesClientDefaults(t *testing.T) {
	source := &http.Client{}
	client := CloneNoRedirects(source, time.Minute)
	if client == source || client.Timeout != time.Minute || source.Timeout != 0 {
		t.Fatalf("source=%+v client=%+v", source, client)
	}
	if err := client.CheckRedirect(&http.Request{}, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatalf("CheckRedirect() error = %v", err)
	}
}

func TestCloneNoRedirectsDoesNotApplyZeroTimeout(t *testing.T) {
	source := &http.Client{Timeout: -time.Second}
	client := CloneNoRedirects(source, 0)
	if client.Timeout != -time.Second || source.Timeout != -time.Second {
		t.Fatalf("source=%+v client=%+v", source, client)
	}
}

func TestReadBounded(t *testing.T) {
	data, truncated, err := ReadBounded(strings.NewReader("abcd"), 4)
	if err != nil || truncated || string(data) != "abcd" {
		t.Fatalf("exact read = %q, truncated=%v, error=%v", data, truncated, err)
	}
	data, truncated, err = ReadBounded(strings.NewReader("abcde"), 4)
	if err != nil || !truncated || string(data) != "abcd" {
		t.Fatalf("bounded read = %q, truncated=%v, error=%v", data, truncated, err)
	}
}

func TestDecodeBoundedJSONAndText(t *testing.T) {
	var decoded map[string]int
	truncated, err := decodeBoundedJSON(strings.NewReader(`{"value":1}`), 64, &decoded)
	if err != nil || truncated || decoded["value"] != 1 {
		t.Fatalf("decoded=%v truncated=%t err=%v", decoded, truncated, err)
	}
	truncated, err = decodeBoundedJSON(strings.NewReader(`{"value":1}`), 4, &decoded)
	if err != nil || !truncated {
		t.Fatalf("truncated=%t err=%v", truncated, err)
	}
	text, truncated, err := readBoundedText(strings.NewReader(" value \n"), 16)
	if err != nil || truncated || text != "value" {
		t.Fatalf("text=%q truncated=%t err=%v", text, truncated, err)
	}
}
