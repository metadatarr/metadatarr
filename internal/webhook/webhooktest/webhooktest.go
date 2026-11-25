// Package webhooktest builds Plex webhook requests for tests, from the
// payloads in internal/webhook/testdata.
package webhooktest

import (
	"bytes"
	"mime/multipart"
	"net/textproto"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Payload returns a payload from internal/webhook/testdata (e.g. "library_new_movie").
func Payload(t testing.TB, name string) []byte {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	b, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Body encodes a payload as Plex sends it: multipart/form-data with a JSON
// "payload" field and, if thumb is not nil, a JPEG "thumb" file before it.
func Body(t testing.TB, payload, thumb []byte) (body *bytes.Buffer, contentType string) {
	t.Helper()
	body = &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	if thumb != nil {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", `form-data; name="thumb"; filename="thumb.jpg"`)
		h.Set("Content-Type", "image/jpeg")
		w, err := mw.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(thumb)
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="payload"`)
	h.Set("Content-Type", "application/json")
	w, err := mw.CreatePart(h)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(payload)
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return body, mw.FormDataContentType()
}
